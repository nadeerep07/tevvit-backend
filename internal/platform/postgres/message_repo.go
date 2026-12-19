package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	notifapp "github.com/tevvit/tevvit-backend/internal/modules/notifications/application"
	notifdomain "github.com/tevvit/tevvit-backend/internal/modules/notifications/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/outbox"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

// MessageRepo stores customer message settings and messages in each shop's tenant schema.
// Messages share notification_outbox with the delivery worker, which only claims PENDING rows.
type MessageRepo struct {
	starter      tenant.TxStarter
	schemaLookup schemaLookupFunc
}

// NewMessageRepo constructs a MessageRepo.
func NewMessageRepo(starter tenant.TxStarter, schemaLookup func(ctx context.Context, organizationID string) (string, error)) *MessageRepo {
	return &MessageRepo{starter: starter, schemaLookup: schemaLookup}
}

var _ notifapp.MessageStore = (*MessageRepo)(nil)

func (r *MessageRepo) GetMessageSettings(ctx context.Context, organizationID string) (map[string]notifapp.MessageSetting, error) {
	out := map[string]notifapp.MessageSetting{}
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		rows, err := tx.Query(ctx, `SELECT event_type, mode, extra_note, template_style FROM customer_message_settings`)
		if err != nil {
			return fmt.Errorf("list message settings: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var st notifapp.MessageSetting
			var mode string
			if err := rows.Scan(&st.Event, &mode, &st.ExtraNote, &st.Style); err != nil {
				return err
			}
			st.Mode = notifapp.MessageMode(mode)
			out[st.Event] = st
		}
		return rows.Err()
	})
	return out, err
}

func (r *MessageRepo) SaveMessageSettings(ctx context.Context, organizationID string, settings []notifapp.MessageSetting, actorUserID string, now time.Time) error {
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		for _, st := range settings {
			if err := tx.Exec(ctx, `
INSERT INTO customer_message_settings (event_type, mode, extra_note, template_style, updated_by, updated_at)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (event_type) DO UPDATE
SET mode = EXCLUDED.mode, extra_note = EXCLUDED.extra_note, template_style = EXCLUDED.template_style,
    updated_by = EXCLUDED.updated_by, updated_at = EXCLUDED.updated_at`,
				st.Event, string(st.Mode), st.ExtraNote, st.Style, nullableUUID(actorUserID), now.UTC()); err != nil {
				return fmt.Errorf("save message setting %s: %w", st.Event, err)
			}
		}
		return nil
	})
}

const customerMessageColumns = `
SELECT n.id::text, n.event_type, COALESCE(n.work_order_id::text, ''), COALESCE(w.reference_id, n.payload_json->'params'->>'work_order_ref', ''),
       COALESCE(n.customer_name, ''), n.recipient_e164, COALESCE(n.message_text, n.payload_json->'params'->>'message_summary', ''),
       n.status, COALESCE(n.delivery_status, ''), n.created_at, n.reviewed_at, COALESCE(n.payload_json->'params', '{}'::jsonb)
FROM notification_outbox n
LEFT JOIN work_orders w ON w.id = n.work_order_id`

// waitingMessageIsCurrent leaves out waiting messages that the order has moved past, such as
// "please approve" after the customer has approved. The rows stay stored and unsent.
const waitingMessageIsCurrent = `(n.status <> 'AWAITING_REVIEW' OR w.id IS NULL OR CASE n.event_type
    WHEN 'WORK_ORDER_RECEIVED' THEN w.status IN ('RECEIVED', 'UNDER_INSPECTION', 'AWAITING_CUSTOMER_APPROVAL', 'APPROVED_WAITING_FOR_SERVICE', 'SERVICE_IN_PROGRESS')
    WHEN 'QUOTATION_READY' THEN w.status = 'AWAITING_CUSTOMER_APPROVAL' AND NOT EXISTS (
        SELECT 1 FROM quotations q
        WHERE q.id::text = n.payload_json->'params'->>'quotation_id' AND q.status <> 'SENT')
    WHEN 'READY_FOR_COLLECTION' THEN w.status = 'READY_FOR_COLLECTION'
    ELSE TRUE END)`

func scanCustomerMessage(row tenant.Row) (notifapp.CustomerMessage, error) {
	var (
		m         notifapp.CustomerMessage
		reviewed  sql.NullTime
		rawParams []byte
	)
	if err := row.Scan(&m.ID, &m.Event, &m.WorkOrderID, &m.WorkOrderRef, &m.CustomerName, &m.RecipientE164,
		&m.Text, &m.Status, &m.DeliveryStatus, &m.CreatedAt, &reviewed, &rawParams); err != nil {
		return m, err
	}
	m.Params = map[string]string{}
	_ = json.Unmarshal(rawParams, &m.Params)
	m.CreatedAt = m.CreatedAt.UTC()
	if reviewed.Valid {
		t := reviewed.Time.UTC()
		m.ReviewedAt = &t
	}
	return m, nil
}

func (r *MessageRepo) CreateCustomerMessage(ctx context.Context, organizationID string, in notifapp.NewCustomerMessage) (notifapp.CustomerMessage, bool, error) {
	id, err := newUUIDv4()
	if err != nil {
		return notifapp.CustomerMessage{}, false, err
	}
	env := outboxPayloadEnvelope{Params: in.Params, Channel: string(integrations.ChannelWhatsAppCloudAPI)}
	if in.Status == notifapp.MessagePending {
		env.Status = string(outbox.StatusPending)
	}
	payload, err := json.Marshal(env)
	if err != nil {
		return notifapp.CustomerMessage{}, false, err
	}
	var (
		out     notifapp.CustomerMessage
		created bool
	)
	err = withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var insertedID string
		insErr := tx.QueryRow(ctx, `
INSERT INTO notification_outbox (id, event_type, channel, work_order_id, recipient_e164, payload_json,
                                 status, idempotency_key, message_text, customer_name, next_attempt_at, created_at, updated_at)
VALUES ($1, $2, 'WHATSAPP', $3, $4, $5::jsonb, $6, $7, $8, $9, $10, $10, $10)
ON CONFLICT (idempotency_key) DO NOTHING
RETURNING id::text`,
			id, in.Event, nullableUUID(in.WorkOrderID), in.RecipientE164, string(payload), in.Status,
			in.IdempotencyKey, in.Text, in.CustomerName, in.CreatedAt.UTC()).Scan(&insertedID)
		switch {
		case insErr == nil:
			created = true
		case isNoRows(insErr):
		default:
			return fmt.Errorf("insert customer message: %w", insErr)
		}
		m, err := scanCustomerMessage(tx.QueryRow(ctx, customerMessageColumns+` WHERE n.idempotency_key = $1`, in.IdempotencyKey))
		out = m
		return err
	})
	return out, created, err
}

func (r *MessageRepo) ListCustomerMessages(ctx context.Context, organizationID string, f notifapp.MessageFilter) ([]notifapp.CustomerMessage, error) {
	out := []notifapp.CustomerMessage{}
	where := []string{"n.message_text IS NOT NULL", waitingMessageIsCurrent}
	args := []any{}
	if v := strings.TrimSpace(f.WorkOrderID); v != "" {
		if !uuidRegex.MatchString(v) {
			return out, nil
		}
		args = append(args, v)
		where = append(where, fmt.Sprintf("n.work_order_id = $%d", len(args)))
	}
	if v := strings.TrimSpace(f.Status); v != "" {
		args = append(args, v)
		where = append(where, fmt.Sprintf("n.status = $%d", len(args)))
	}
	args = append(args, f.Limit)
	q := customerMessageColumns + ` WHERE ` + strings.Join(where, " AND ") +
		fmt.Sprintf(` ORDER BY n.created_at DESC, n.id DESC LIMIT $%d`, len(args))
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		rows, err := tx.Query(ctx, q, args...)
		if err != nil {
			return fmt.Errorf("list customer messages: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			m, err := scanCustomerMessage(rows)
			if err != nil {
				return err
			}
			out = append(out, m)
		}
		return rows.Err()
	})
	return out, err
}

func (r *MessageRepo) GetCustomerMessage(ctx context.Context, organizationID, messageID string) (notifapp.CustomerMessage, error) {
	if !uuidRegex.MatchString(strings.TrimSpace(messageID)) {
		return notifapp.CustomerMessage{}, notifdomain.ErrMessageNotFound
	}
	var out notifapp.CustomerMessage
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		m, err := scanCustomerMessage(tx.QueryRow(ctx, customerMessageColumns+` WHERE n.id = $1 AND n.message_text IS NOT NULL`, messageID))
		if isNoRows(err) {
			return notifdomain.ErrMessageNotFound
		}
		out = m
		return err
	})
	return out, err
}

// ResolveCustomerMessage changes an AWAITING_REVIEW message. Moving to PENDING hands it to the
// delivery worker with the final text. The WHERE clause makes double-sends impossible and refuses
// a price that was replaced or answered, for example on a screen that was not refreshed.
func (r *MessageRepo) ResolveCustomerMessage(ctx context.Context, organizationID, messageID, status, text string, params map[string]string, actorUserID string, now time.Time) (notifapp.CustomerMessage, error) {
	if !uuidRegex.MatchString(strings.TrimSpace(messageID)) {
		return notifapp.CustomerMessage{}, notifdomain.ErrMessageNotFound
	}
	envStatus := ""
	if status == notifapp.MessagePending {
		envStatus = string(outbox.StatusPending)
	}
	extra := map[string]string{"message_summary": text}
	for k, v := range params {
		extra[k] = v
	}
	extraJSON, err := json.Marshal(extra)
	if err != nil {
		return notifapp.CustomerMessage{}, err
	}
	var out notifapp.CustomerMessage
	err = withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var id string
		err := tx.QueryRow(ctx, `
UPDATE notification_outbox
SET status = $2,
    message_text = $3,
    payload_json = jsonb_set(
        jsonb_set(payload_json, '{params}', COALESCE(payload_json->'params', '{}'::jsonb) || $7::jsonb),
        '{status}', to_jsonb($4::text)),
    reviewed_by = CASE WHEN $2 = 'AWAITING_REVIEW' THEN reviewed_by ELSE $5::uuid END,
    reviewed_at = CASE WHEN $2 = 'AWAITING_REVIEW' THEN reviewed_at ELSE $6 END,
    next_attempt_at = $6,
    updated_at = $6
WHERE id = $1 AND status = 'AWAITING_REVIEW'
  AND ($2 = 'SKIPPED' OR event_type <> 'QUOTATION_READY' OR EXISTS (
    SELECT 1 FROM notification_outbox n LEFT JOIN work_orders w ON w.id = n.work_order_id
    WHERE n.id = $1 AND `+waitingMessageIsCurrent+`))
RETURNING id::text`, messageID, status, text, envStatus, nullableUUID(actorUserID), now.UTC(), string(extraJSON)).Scan(&id)
		if isNoRows(err) {
			var exists bool
			if qErr := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM notification_outbox WHERE id = $1 AND message_text IS NOT NULL)`, messageID).Scan(&exists); qErr != nil {
				return qErr
			}
			if exists {
				return notifdomain.ErrMessageNotAwaitingReview
			}
			return notifdomain.ErrMessageNotFound
		}
		if err != nil {
			return fmt.Errorf("update customer message: %w", err)
		}
		m, err := scanCustomerMessage(tx.QueryRow(ctx, customerMessageColumns+` WHERE n.id = $1`, messageID))
		out = m
		return err
	})
	return out, err
}
