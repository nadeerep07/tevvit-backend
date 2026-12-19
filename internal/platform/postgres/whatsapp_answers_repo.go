package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	woapp "github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/whatsapp"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

// WhatsAppAnswersRepo remembers automatic answers already sent and finds a customer's shop.
type WhatsAppAnswersRepo struct {
	starter tenant.TxStarter
}

var _ whatsapp.ReplyDirectory = (*WhatsAppAnswersRepo)(nil)

// NewWhatsAppAnswersRepo constructs a WhatsAppAnswersRepo.
func NewWhatsAppAnswersRepo(starter tenant.TxStarter) *WhatsAppAnswersRepo {
	return &WhatsAppAnswersRepo{starter: starter}
}

// ClaimReply records an answer under key unless one was sent within window.
func (r *WhatsAppAnswersRepo) ClaimReply(ctx context.Context, key string, now time.Time, window time.Duration) (bool, error) {
	key = strings.TrimSpace(key)
	if key == "" || len(key) > 200 {
		return false, nil
	}
	tx, err := r.starter.BeginTx(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var claimed string
	err = tx.QueryRow(ctx, `
INSERT INTO platform.whatsapp_answers (answer_key, sent_at) VALUES ($1, $2)
ON CONFLICT (answer_key) DO UPDATE SET sent_at = EXCLUDED.sent_at
WHERE platform.whatsapp_answers.sent_at < $3
RETURNING answer_key`, key, now.UTC(), now.Add(-window).UTC()).Scan(&claimed)
	if isNoRows(err) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim whatsapp answer: %w", err)
	}
	return true, tx.Commit(ctx)
}

// HasReply reports whether an answer is recorded under key.
func (r *WhatsAppAnswersRepo) HasReply(ctx context.Context, key string) (bool, error) {
	tx, err := r.starter.BeginTx(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var found bool
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM platform.whatsapp_answers WHERE answer_key = $1)`, strings.TrimSpace(key)).Scan(&found)
	return found, err
}

// ShopForCustomer returns the shop that most recently messaged this number (last 90 days).
func (r *WhatsAppAnswersRepo) ShopForCustomer(ctx context.Context, senderDigits string) (whatsapp.ShopContact, error) {
	digits := digitsOf(senderDigits)
	if len(digits) < 7 {
		return whatsapp.ShopContact{}, nil
	}
	tenants, err := listActiveReadyTenants(ctx, r.starter)
	if err != nil {
		return whatsapp.ShopContact{}, err
	}
	var (
		bestOrg string
		bestAt  time.Time
	)
	for _, info := range tenants {
		tctx, err := tenant.WithInfo(ctx, info)
		if err != nil {
			return whatsapp.ShopContact{}, err
		}
		err = tenant.WithTenantTx(tctx, r.starter, func(ctx context.Context, tx tenant.Tx) error {
			var at sql.NullTime
			if err := tx.QueryRow(ctx, `
SELECT MAX(created_at) FROM notification_outbox
WHERE recipient_e164 = $1 AND created_at > NOW() - INTERVAL '90 days'`, "+"+digits).Scan(&at); err != nil {
				return err
			}
			if at.Valid && at.Time.After(bestAt) {
				bestAt, bestOrg = at.Time, info.OrganizationID
			}
			return nil
		})
		if err != nil {
			return whatsapp.ShopContact{}, fmt.Errorf("find customer's shop in %s: %w", info.SchemaName, err)
		}
	}
	if bestOrg == "" {
		return whatsapp.ShopContact{}, nil
	}
	tx, err := r.starter.BeginTx(ctx)
	if err != nil {
		return whatsapp.ShopContact{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var out whatsapp.ShopContact
	var phone sql.NullString
	if err := tx.QueryRow(ctx, `
SELECT COALESCE(NULLIF(trade_name, ''), business_name), contact_phone
FROM platform.organizations WHERE id = $1`, bestOrg).Scan(&out.Name, &phone); err != nil {
		return whatsapp.ShopContact{}, fmt.Errorf("load shop contact: %w", err)
	}
	out.Phone = strings.TrimSpace(phone.String)
	return out, nil
}

func digitsOf(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// CancelRequestRepo stores customers' cancel requests in each shop's tenant schema.
type CancelRequestRepo struct {
	starter      tenant.TxStarter
	schemaLookup schemaLookupFunc
}

var _ woapp.CancelRequestStore = (*CancelRequestRepo)(nil)

// NewCancelRequestRepo constructs a CancelRequestRepo.
func NewCancelRequestRepo(starter tenant.TxStarter, schemaLookup func(ctx context.Context, organizationID string) (string, error)) *CancelRequestRepo {
	return &CancelRequestRepo{starter: starter, schemaLookup: schemaLookup}
}

// RecordCancelRequest opens a request, or reopens a resolved one when the customer asks again.
func (r *CancelRequestRepo) RecordCancelRequest(ctx context.Context, organizationID, workOrderID, providerMessageID string, at time.Time) (bool, error) {
	if !uuidRegex.MatchString(workOrderID) {
		return false, woapp.ErrCancelRequestNotFound
	}
	created := false
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var id string
		err := tx.QueryRow(ctx, `
INSERT INTO work_order_cancel_requests (work_order_id, requested_at, provider_message_id)
VALUES ($1, $2, NULLIF($3, ''))
ON CONFLICT (work_order_id) DO UPDATE
SET requested_at = EXCLUDED.requested_at, provider_message_id = EXCLUDED.provider_message_id,
    resolved_at = NULL, resolved_by = NULL, resolution = NULL
WHERE work_order_cancel_requests.resolved_at IS NOT NULL
  AND work_order_cancel_requests.provider_message_id IS DISTINCT FROM EXCLUDED.provider_message_id
RETURNING work_order_id::text`,
			workOrderID, at.UTC(), strings.TrimSpace(providerMessageID)).Scan(&id)
		if isNoRows(err) {
			return nil
		}
		created = err == nil
		return err
	})
	return created, err
}

const cancelRequestColumns = `
SELECT r.work_order_id::text, w.reference_id, w.item_name, COALESCE(c.full_name, ''), w.status,
       r.requested_at, r.resolved_at, COALESCE(r.resolution, '')
FROM work_order_cancel_requests r
JOIN work_orders w ON w.id = r.work_order_id
LEFT JOIN customers c ON c.id = w.customer_id`

func scanCancelRequest(row tenant.Row) (woapp.CancelRequest, error) {
	var (
		cr       woapp.CancelRequest
		resolved sql.NullTime
	)
	if err := row.Scan(&cr.WorkOrderID, &cr.ReferenceID, &cr.ItemName, &cr.CustomerName, &cr.Status,
		&cr.RequestedAt, &resolved, &cr.Resolution); err != nil {
		return cr, err
	}
	cr.RequestedAt = cr.RequestedAt.UTC()
	if resolved.Valid {
		t := resolved.Time.UTC()
		cr.ResolvedAt = &t
	}
	return cr, nil
}

// ListOpenCancelRequests returns unresolved requests, newest first.
func (r *CancelRequestRepo) ListOpenCancelRequests(ctx context.Context, organizationID string) ([]woapp.CancelRequest, error) {
	out := []woapp.CancelRequest{}
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		rows, err := tx.Query(ctx, cancelRequestColumns+` WHERE r.resolved_at IS NULL ORDER BY r.requested_at DESC LIMIT 100`)
		if err != nil {
			return fmt.Errorf("list cancel requests: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			cr, err := scanCancelRequest(rows)
			if err != nil {
				return err
			}
			out = append(out, cr)
		}
		return rows.Err()
	})
	return out, err
}

// GetOpenCancelRequest returns the open request for an order, or nil.
func (r *CancelRequestRepo) GetOpenCancelRequest(ctx context.Context, organizationID, workOrderID string) (*woapp.CancelRequest, error) {
	if !uuidRegex.MatchString(workOrderID) {
		return nil, nil
	}
	var out *woapp.CancelRequest
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		cr, err := scanCancelRequest(tx.QueryRow(ctx, cancelRequestColumns+` WHERE r.work_order_id = $1 AND r.resolved_at IS NULL`, workOrderID))
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return err
		}
		out = &cr
		return nil
	})
	return out, err
}

// ResolveCancelRequest closes the open request for an order.
func (r *CancelRequestRepo) ResolveCancelRequest(ctx context.Context, organizationID, workOrderID, resolution, actorUserID string, at time.Time) error {
	if !uuidRegex.MatchString(workOrderID) {
		return woapp.ErrCancelRequestNotFound
	}
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var id string
		err := tx.QueryRow(ctx, `
UPDATE work_order_cancel_requests
SET resolved_at = $2, resolved_by = $3, resolution = $4
WHERE work_order_id = $1 AND resolved_at IS NULL
RETURNING work_order_id::text`, workOrderID, at.UTC(), nullableUUID(actorUserID), resolution).Scan(&id)
		if isNoRows(err) {
			return woapp.ErrCancelRequestNotFound
		}
		return err
	})
}
