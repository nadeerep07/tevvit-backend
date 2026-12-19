package postgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	notifapp "github.com/tevvit/tevvit-backend/internal/modules/notifications/application"
	notifdomain "github.com/tevvit/tevvit-backend/internal/modules/notifications/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations"
	"github.com/tevvit/tevvit-backend/internal/platform/integrations/outbox"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

var (
	_ outbox.OutboxStore              = (*OutboxRepo)(nil)
	_ notifapp.NotificationRepository = (*OutboxRepo)(nil)
)

// outboxPayloadEnvelope stores the job payload alongside rich Go-level metadata inside payload_json
// so SQL CHECK constraints on notification_outbox.channel and notification_outbox.status are always satisfied.
type outboxPayloadEnvelope struct {
	Params            map[string]string `json:"params,omitempty"`
	Channel           string            `json:"channel,omitempty"`
	Status            string            `json:"status,omitempty"`
	MaxAttempts       int               `json:"max_attempts,omitempty"`
	ProviderMessageID string            `json:"provider_message_id,omitempty"`
	ManualShareURL    string            `json:"manual_share_url,omitempty"`
}

// OutboxRepo implements outbox.OutboxStore against per-tenant notification_outbox tables.
type OutboxRepo struct {
	starter      tenant.TxStarter
	schemaLookup schemaLookupFunc
}

// NewOutboxRepo constructs a PostgreSQL-backed persistent OutboxStore operating inside tenant schemas.
func NewOutboxRepo(starter tenant.TxStarter, schemaLookup func(ctx context.Context, organizationID string) (string, error)) *OutboxRepo {
	return &OutboxRepo{
		starter:      starter,
		schemaLookup: schemaLookup,
	}
}

// Enqueue persists a durable notification job into the target organization's tenant schema.
// If a job with the same idempotency_key already exists, it returns the existing job with inserted=false.
func (r *OutboxRepo) Enqueue(ctx context.Context, job outbox.OutboxJob) (outbox.OutboxJob, bool, error) {
	if strings.TrimSpace(job.OrganizationID) == "" {
		return outbox.OutboxJob{}, false, errors.New("organization_id is required")
	}
	if strings.TrimSpace(job.IdempotencyKey) == "" {
		return outbox.OutboxJob{}, false, errors.New("idempotency_key is required")
	}
	if !job.EventType.IsValid() {
		return outbox.OutboxJob{}, false, fmt.Errorf("invalid event_type %q", job.EventType)
	}
	if !job.Channel.IsValid() {
		return outbox.OutboxJob{}, false, fmt.Errorf("invalid channel %q", job.Channel)
	}

	now := time.Now().UTC()
	if !uuidRegex.MatchString(strings.TrimSpace(job.ID)) {
		id, err := newUUIDv4()
		if err != nil {
			return outbox.OutboxJob{}, false, err
		}
		job.ID = id
	}
	if job.Status == "" {
		job.Status = outbox.StatusPending
	}
	if job.MaxAttempts <= 0 {
		job.MaxAttempts = outbox.DefaultMaxAttempts
	}
	if job.CreatedAt.IsZero() {
		job.CreatedAt = now
	}
	if job.UpdatedAt.IsZero() {
		job.UpdatedAt = now
	}
	if job.NextAttemptAt.IsZero() {
		job.NextAttemptAt = now
	}
	if job.Payload != nil {
		job.Payload = maps.Clone(job.Payload)
	}

	payloadJSON, err := encodeOutboxPayload(job)
	if err != nil {
		return outbox.OutboxJob{}, false, fmt.Errorf("encode outbox payload: %w", err)
	}

	var (
		stored   outbox.OutboxJob
		inserted bool
	)
	err = withTenantTx(ctx, r.starter, r.schemaLookup, job.OrganizationID, func(ctx context.Context, tx tenant.Tx) error {
		var insertedID string
		insertErr := tx.QueryRow(ctx, `
			INSERT INTO notification_outbox (
				id, event_type, channel, work_order_id, recipient_e164,
				payload_json, status, idempotency_key, attempt_count,
				last_error, next_attempt_at, created_at, updated_at
			) VALUES (
				$1, $2, $3, $4, $5,
				$6::jsonb, $7, $8, $9,
				$10, $11, $12, $13
			)
			ON CONFLICT (idempotency_key) DO NOTHING
			RETURNING id::text
		`,
			job.ID,
			string(job.EventType),
			mapOutboxChannelToDB(job.Channel),
			nullableUUID(job.WorkOrderID),
			job.RecipientE164,
			payloadJSON,
			mapOutboxStatusToDB(job.Status),
			job.IdempotencyKey,
			job.AttemptCount,
			tenantNullString(job.LastError),
			job.NextAttemptAt.UTC(),
			job.CreatedAt.UTC(),
			job.UpdatedAt.UTC(),
		).Scan(&insertedID)
		if insertErr == nil {
			stored = job
			inserted = true
			return nil
		}
		if !isNoRows(insertErr) {
			return fmt.Errorf("insert notification outbox job: %w", insertErr)
		}

		// Duplicate idempotency_key: load and return existing durable row.
		existing, err := scanOutboxRow(tx.QueryRow(ctx, `
			SELECT id::text, event_type, channel, work_order_id::text, recipient_e164,
				payload_json, status, idempotency_key, attempt_count,
				last_error, next_attempt_at, created_at, updated_at
			FROM notification_outbox
			WHERE idempotency_key = $1
			LIMIT 1
		`, job.IdempotencyKey), job.OrganizationID)
		if err != nil {
			return fmt.Errorf("load existing outbox job by idempotency key: %w", err)
		}
		stored = existing
		inserted = false
		return nil
	})
	if err != nil {
		return outbox.OutboxJob{}, false, err
	}
	return stored, inserted, nil
}

// abandonedAfter is when a message taken by a worker that stopped is tried again. It is longer than
// a whole batch can take, so a working worker never loses its message to another one.
const abandonedAfter = 15 * time.Minute

// ClaimPending atomically claims up to limit due PENDING jobs across all active READY tenant schemas
// using FOR UPDATE SKIP LOCKED inside each tenant transaction.
func (r *OutboxRepo) ClaimPending(ctx context.Context, now time.Time, limit int) ([]outbox.OutboxJob, error) {
	if limit <= 0 {
		limit = outbox.DefaultBatchSize
	}

	tenants, err := listActiveReadyTenants(ctx, r.starter)
	if err != nil {
		return nil, err
	}

	nowUTC := now.UTC()
	claimed := make([]outbox.OutboxJob, 0, limit)
	remaining := limit

	for _, info := range tenants {
		if remaining <= 0 {
			break
		}
		if ctx.Err() != nil {
			return claimed, ctx.Err()
		}

		tctx, err := tenant.WithInfo(ctx, info)
		if err != nil {
			continue
		}

		err = tenant.WithTenantTx(tctx, r.starter, func(ctx context.Context, tx tenant.Tx) error {
			// A price that was replaced, answered or cancelled while its message waited is not sent.
			if err := tx.Exec(ctx, `
				UPDATE notification_outbox n
				SET status = 'SKIPPED', updated_at = $1, last_error = 'the price changed before this message was sent',
					payload_json = jsonb_set(n.payload_json, '{status}', '""'::jsonb)
				WHERE n.status = 'PENDING' AND n.event_type = 'QUOTATION_READY'
				  AND EXISTS (SELECT 1 FROM quotations q
					WHERE q.id::text = n.payload_json->'params'->>'quotation_id' AND q.status <> 'SENT')
			`, nowUTC); err != nil {
				return fmt.Errorf("skip outdated price messages in %s: %w", info.SchemaName, err)
			}
			rows, err := tx.Query(ctx, `
				WITH due AS (
					SELECT id
					FROM notification_outbox
					WHERE (status = 'PENDING' AND next_attempt_at <= $1)
					   OR (status = 'PROCESSING' AND updated_at < $4)
					ORDER BY next_attempt_at ASC, id ASC
					LIMIT $2
					FOR UPDATE SKIP LOCKED
				)
				UPDATE notification_outbox n
				SET status = 'PROCESSING',
					updated_at = $3
				FROM due
				WHERE n.id = due.id
				RETURNING n.id::text, n.event_type, n.channel, n.work_order_id::text,
					n.recipient_e164, n.payload_json, n.status, n.idempotency_key,
					n.attempt_count, n.last_error, n.next_attempt_at, n.created_at, n.updated_at
			`, nowUTC, remaining, nowUTC, nowUTC.Add(-abandonedAfter))
			if err != nil {
				return fmt.Errorf("claim pending outbox jobs in %s: %w", info.SchemaName, err)
			}
			defer func() {
				_ = rows.Close()
			}()

			for rows.Next() {
				job, err := scanOutboxRow(rows, info.OrganizationID)
				if err != nil {
					return fmt.Errorf("scan claimed outbox job in %s: %w", info.SchemaName, err)
				}
				job.Status = outbox.StatusProcessing
				job.UpdatedAt = nowUTC
				claimed = append(claimed, job)
				remaining--
			}
			return rows.Err()
		})
		if err != nil {
			return claimed, err
		}
	}

	return claimed, nil
}

// Update persists status, retry, and provider metadata changes to an existing outbox job.
func (r *OutboxRepo) Update(ctx context.Context, job outbox.OutboxJob) error {
	payloadJSON, err := encodeOutboxPayload(job)
	if err != nil {
		return fmt.Errorf("encode outbox payload: %w", err)
	}
	if job.UpdatedAt.IsZero() {
		job.UpdatedAt = time.Now().UTC()
	}

	updateFn := func(ctx context.Context, tx tenant.Tx) (bool, error) {
		var updatedID string
		err := tx.QueryRow(ctx, `
			UPDATE notification_outbox
			SET status = $2,
				payload_json = $3::jsonb,
				attempt_count = $4,
				last_error = $5,
				next_attempt_at = $6,
				updated_at = $7
			WHERE id = $1
			RETURNING id::text
		`,
			job.ID,
			mapOutboxStatusToDB(job.Status),
			payloadJSON,
			job.AttemptCount,
			tenantNullString(job.LastError),
			job.NextAttemptAt.UTC(),
			job.UpdatedAt.UTC(),
		).Scan(&updatedID)
		if isNoRows(err) {
			return false, nil
		}
		if err != nil {
			return false, fmt.Errorf("update outbox job: %w", err)
		}
		return true, nil
	}

	if strings.TrimSpace(job.OrganizationID) != "" {
		var found bool
		err := withTenantTx(ctx, r.starter, r.schemaLookup, job.OrganizationID, func(ctx context.Context, tx tenant.Tx) error {
			var uErr error
			found, uErr = updateFn(ctx, tx)
			return uErr
		})
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("outbox job %q not found", job.ID)
		}
		return nil
	}

	tenants, err := listActiveReadyTenants(ctx, r.starter)
	if err != nil {
		return err
	}
	for _, info := range tenants {
		tctx, err := tenant.WithInfo(ctx, info)
		if err != nil {
			continue
		}
		var found bool
		err = tenant.WithTenantTx(tctx, r.starter, func(ctx context.Context, tx tenant.Tx) error {
			var uErr error
			found, uErr = updateFn(ctx, tx)
			return uErr
		})
		if err != nil {
			return err
		}
		if found {
			return nil
		}
	}
	return fmt.Errorf("outbox job %q not found", job.ID)
}

// Get retrieves an outbox job by ID across active READY tenant schemas.
func (r *OutboxRepo) Get(ctx context.Context, id string) (outbox.OutboxJob, bool, error) {
	jobID := strings.TrimSpace(id)
	if !uuidRegex.MatchString(jobID) {
		return outbox.OutboxJob{}, false, nil
	}

	tenants, err := listActiveReadyTenants(ctx, r.starter)
	if err != nil {
		return outbox.OutboxJob{}, false, err
	}

	for _, info := range tenants {
		tctx, err := tenant.WithInfo(ctx, info)
		if err != nil {
			continue
		}
		var (
			foundJob outbox.OutboxJob
			found    bool
		)
		err = tenant.WithTenantTx(tctx, r.starter, func(ctx context.Context, tx tenant.Tx) error {
			job, scanErr := scanOutboxRow(tx.QueryRow(ctx, `
				SELECT id::text, event_type, channel, work_order_id::text, recipient_e164,
					payload_json, status, idempotency_key, attempt_count,
					last_error, next_attempt_at, created_at, updated_at
				FROM notification_outbox
				WHERE id = $1
				LIMIT 1
			`, jobID), info.OrganizationID)
			if isNoRows(scanErr) {
				return nil
			}
			if scanErr != nil {
				return fmt.Errorf("get outbox job in %s: %w", info.SchemaName, scanErr)
			}
			foundJob = job
			found = true
			return nil
		})
		if err != nil {
			return outbox.OutboxJob{}, false, err
		}
		if found {
			return foundJob, true, nil
		}
	}

	return outbox.OutboxJob{}, false, nil
}

// MarkSent transitions an outbox job to SUCCEEDED (SQL status='SENT') and records providerMessageID.
func (r *OutboxRepo) MarkSent(ctx context.Context, organizationID, jobID, providerMessageID string) error {
	return r.mutateJob(ctx, organizationID, jobID, func(job *outbox.OutboxJob, now time.Time) {
		job.Status = outbox.StatusSucceeded
		job.AttemptCount++
		job.LastError = ""
		job.ProviderMessageID = strings.TrimSpace(providerMessageID)
		job.UpdatedAt = now
	})
}

// MarkFailed records a dispatch failure, either scheduling a retry (PENDING) or dead-lettering (DEAD_LETTERED).
func (r *OutboxRepo) MarkFailed(ctx context.Context, organizationID, jobID, lastError string, nextAttemptAt time.Time, deadLetter bool) error {
	return r.mutateJob(ctx, organizationID, jobID, func(job *outbox.OutboxJob, now time.Time) {
		job.AttemptCount++
		job.LastError = strings.TrimSpace(lastError)
		job.UpdatedAt = now
		if deadLetter {
			job.Status = outbox.StatusDeadLettered
		} else {
			job.Status = outbox.StatusPending
			if !nextAttemptAt.IsZero() {
				job.NextAttemptAt = nextAttemptAt.UTC()
			}
		}
	})
}

// MarkSuppressed marks an outbox job as SUPPRESSED when the notification channel is disabled.
func (r *OutboxRepo) MarkSuppressed(ctx context.Context, organizationID, jobID, reason string) error {
	return r.mutateJob(ctx, organizationID, jobID, func(job *outbox.OutboxJob, now time.Time) {
		job.Status = outbox.StatusSuppressed
		job.LastError = strings.TrimSpace(reason)
		job.UpdatedAt = now
	})
}

func (r *OutboxRepo) mutateJob(ctx context.Context, organizationID, jobID string, mutate func(job *outbox.OutboxJob, now time.Time)) error {
	now := time.Now().UTC()
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		job, err := scanOutboxRow(tx.QueryRow(ctx, `
			SELECT id::text, event_type, channel, work_order_id::text, recipient_e164,
				payload_json, status, idempotency_key, attempt_count,
				last_error, next_attempt_at, created_at, updated_at
			FROM notification_outbox
			WHERE id = $1
			FOR UPDATE
		`, jobID), organizationID)
		if isNoRows(err) {
			return fmt.Errorf("outbox job %q not found", jobID)
		}
		if err != nil {
			return fmt.Errorf("load outbox job for update: %w", err)
		}

		mutate(&job, now)
		payloadJSON, err := encodeOutboxPayload(job)
		if err != nil {
			return fmt.Errorf("encode outbox payload: %w", err)
		}

		return tx.Exec(ctx, `
			UPDATE notification_outbox
			SET status = $2,
				payload_json = $3::jsonb,
				attempt_count = $4,
				last_error = $5,
				next_attempt_at = $6,
				updated_at = $7
			WHERE id = $1
		`,
			job.ID,
			mapOutboxStatusToDB(job.Status),
			payloadJSON,
			job.AttemptCount,
			tenantNullString(job.LastError),
			job.NextAttemptAt.UTC(),
			job.UpdatedAt.UTC(),
		)
	})
}

func mapOutboxChannelToDB(ch integrations.NotificationChannel) string {
	switch ch {
	case integrations.ChannelWhatsAppCloudAPI, integrations.ChannelWhatsAppManualShare:
		return "WHATSAPP"
	case integrations.ChannelEmail:
		return "EMAIL"
	case integrations.ChannelSMS:
		return "SMS"
	default:
		return "WHATSAPP"
	}
}

func mapDBChannelToDomain(dbChannel string) integrations.NotificationChannel {
	switch strings.ToUpper(strings.TrimSpace(dbChannel)) {
	case "EMAIL":
		return integrations.ChannelEmail
	case "SMS":
		return integrations.ChannelSMS
	default:
		return integrations.ChannelWhatsAppCloudAPI
	}
}

func mapOutboxStatusToDB(st outbox.JobStatus) string {
	switch st {
	case outbox.StatusPending:
		return "PENDING"
	case outbox.StatusProcessing:
		return "PROCESSING"
	case outbox.StatusSucceeded:
		return "SENT"
	case outbox.StatusManualPrepared:
		return "DELIVERED"
	case outbox.StatusSuppressed:
		return "FAILED"
	case outbox.StatusDeadLettered:
		return "DEAD_LETTER"
	default:
		return "PENDING"
	}
}

func mapDBStatusToDomain(dbStatus string) outbox.JobStatus {
	switch strings.ToUpper(strings.TrimSpace(dbStatus)) {
	case "PENDING":
		return outbox.StatusPending
	case "PROCESSING":
		return outbox.StatusProcessing
	case "SENT":
		return outbox.StatusSucceeded
	case "DELIVERED":
		return outbox.StatusManualPrepared
	case "FAILED":
		return outbox.StatusSuppressed
	case "DEAD_LETTER":
		return outbox.StatusDeadLettered
	default:
		return outbox.StatusPending
	}
}

func encodeOutboxPayload(job outbox.OutboxJob) (string, error) {
	env := outboxPayloadEnvelope{
		Params:            job.Payload,
		Channel:           string(job.Channel),
		Status:            string(job.Status),
		MaxAttempts:       job.MaxAttempts,
		ProviderMessageID: job.ProviderMessageID,
		ManualShareURL:    job.ManualShareURL,
	}
	b, err := json.Marshal(env)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func scanOutboxRow(row tenant.Row, organizationID string) (outbox.OutboxJob, error) {
	var (
		job         outbox.OutboxJob
		eventType   string
		dbChannel   string
		workOrderID sql.NullString
		rawPayload  []byte
		dbStatus    string
		lastError   sql.NullString
	)
	if err := row.Scan(
		&job.ID,
		&eventType,
		&dbChannel,
		&workOrderID,
		&job.RecipientE164,
		&rawPayload,
		&dbStatus,
		&job.IdempotencyKey,
		&job.AttemptCount,
		&lastError,
		&job.NextAttemptAt,
		&job.CreatedAt,
		&job.UpdatedAt,
	); err != nil {
		return outbox.OutboxJob{}, err
	}

	job.OrganizationID = organizationID
	job.EventType = integrations.BusinessEvent(eventType)
	job.WorkOrderID = workOrderID.String
	job.LastError = lastError.String
	job.Channel = mapDBChannelToDomain(dbChannel)
	job.Status = mapDBStatusToDomain(dbStatus)
	job.MaxAttempts = outbox.DefaultMaxAttempts

	if len(rawPayload) > 0 {
		var env outboxPayloadEnvelope
		if err := json.Unmarshal(rawPayload, &env); err == nil {
			if env.Params != nil {
				job.Payload = env.Params
			}
			if ch := integrations.NotificationChannel(env.Channel); ch.IsValid() {
				job.Channel = ch
			}
			if env.Status != "" && dbStatus != "PROCESSING" {
				job.Status = outbox.JobStatus(env.Status)
			}
			if env.MaxAttempts > 0 {
				job.MaxAttempts = env.MaxAttempts
			}
			job.ProviderMessageID = env.ProviderMessageID
			job.ManualShareURL = env.ManualShareURL
		}
	}
	return job, nil
}

// ListByOrganization lists recent notification outbox jobs for organizationID joined with work_orders.reference_id.
func (r *OutboxRepo) ListByOrganization(ctx context.Context, organizationID, statusFilter string, limit int) (notifdomain.NotificationFeedResult, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	result := notifdomain.NotificationFeedResult{
		Items: []notifdomain.NotificationFeedItem{},
	}

	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.QueryRow(ctx, `
			SELECT COUNT(*)
			FROM notification_outbox
			WHERE status IN ('FAILED', 'DEAD_LETTER')
		`).Scan(&result.FailedCount); err != nil {
			return fmt.Errorf("count failed notifications: %w", err)
		}

		status := strings.ToUpper(strings.TrimSpace(statusFilter))
		var (
			countQuery string
			listQuery  string
			args       []any
		)
		if status == "FAILED" {
			countQuery = `SELECT COUNT(*) FROM notification_outbox WHERE status IN ('FAILED', 'DEAD_LETTER')`
			if err := tx.QueryRow(ctx, countQuery).Scan(&result.Total); err != nil {
				return fmt.Errorf("count filtered notifications: %w", err)
			}
			listQuery = `
				SELECT n.id::text, n.event_type, n.channel, n.work_order_id::text, COALESCE(w.reference_id, ''),
					n.recipient_e164, n.status, n.attempt_count, n.last_error, n.next_attempt_at, n.created_at, n.updated_at
				FROM notification_outbox n
				LEFT JOIN work_orders w ON w.id = n.work_order_id
				WHERE n.status IN ('FAILED', 'DEAD_LETTER')
				ORDER BY n.created_at DESC, n.id DESC
				LIMIT $1`
			args = []any{limit}
		} else if status != "" {
			countQuery = `SELECT COUNT(*) FROM notification_outbox WHERE status = $1`
			if err := tx.QueryRow(ctx, countQuery, status).Scan(&result.Total); err != nil {
				return fmt.Errorf("count filtered notifications: %w", err)
			}
			listQuery = `
				SELECT n.id::text, n.event_type, n.channel, n.work_order_id::text, COALESCE(w.reference_id, ''),
					n.recipient_e164, n.status, n.attempt_count, n.last_error, n.next_attempt_at, n.created_at, n.updated_at
				FROM notification_outbox n
				LEFT JOIN work_orders w ON w.id = n.work_order_id
				WHERE n.status = $1
				ORDER BY n.created_at DESC, n.id DESC
				LIMIT $2`
			args = []any{status, limit}
		} else {
			countQuery = `SELECT COUNT(*) FROM notification_outbox`
			if err := tx.QueryRow(ctx, countQuery).Scan(&result.Total); err != nil {
				return fmt.Errorf("count notifications: %w", err)
			}
			listQuery = `
				SELECT n.id::text, n.event_type, n.channel, n.work_order_id::text, COALESCE(w.reference_id, ''),
					n.recipient_e164, n.status, n.attempt_count, n.last_error, n.next_attempt_at, n.created_at, n.updated_at
				FROM notification_outbox n
				LEFT JOIN work_orders w ON w.id = n.work_order_id
				ORDER BY n.created_at DESC, n.id DESC
				LIMIT $1`
			args = []any{limit}
		}

		rows, err := tx.Query(ctx, listQuery, args...)
		if err != nil {
			return fmt.Errorf("list organization notifications: %w", err)
		}
		defer func() {
			_ = rows.Close()
		}()

		items := make([]notifdomain.NotificationFeedItem, 0)
		for rows.Next() {
			item, scanErr := scanNotificationFeedItem(rows)
			if scanErr != nil {
				return fmt.Errorf("scan notification feed item: %w", scanErr)
			}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("iterate notification feed: %w", err)
		}
		result.Items = items
		return nil
	})
	if err != nil {
		return notifdomain.NotificationFeedResult{}, err
	}
	return result, nil
}

// RetryByID idempotently resets a FAILED or DEAD_LETTER notification outbox job to PENDING with next_attempt_at=NOW().
func (r *OutboxRepo) RetryByID(ctx context.Context, organizationID, notificationID string, now time.Time) (notifdomain.NotificationFeedItem, error) {
	if !uuidRegex.MatchString(strings.TrimSpace(notificationID)) {
		return notifdomain.NotificationFeedItem{}, notifdomain.ErrNotificationNotFound
	}

	var out notifdomain.NotificationFeedItem
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var (
			item        notifdomain.NotificationFeedItem
			workOrderID sql.NullString
			lastError   sql.NullString
			rawPayload  []byte
		)
		err := tx.QueryRow(ctx, `
			SELECT n.id::text, n.event_type, n.channel, n.work_order_id::text, COALESCE(w.reference_id, ''),
				n.recipient_e164, n.status, n.attempt_count, n.last_error, n.next_attempt_at, n.created_at, n.updated_at,
				n.payload_json
			FROM notification_outbox n
			LEFT JOIN work_orders w ON w.id = n.work_order_id
			WHERE n.id = $1
			FOR UPDATE OF n
		`, notificationID).Scan(
			&item.ID,
			&item.EventType,
			&item.Channel,
			&workOrderID,
			&item.WorkOrderReferenceID,
			&item.RecipientE164,
			&item.Status,
			&item.AttemptCount,
			&lastError,
			&item.NextAttemptAt,
			&item.CreatedAt,
			&item.UpdatedAt,
			&rawPayload,
		)
		if isNoRows(err) {
			return notifdomain.ErrNotificationNotFound
		}
		if err != nil {
			return fmt.Errorf("load notification for retry: %w", err)
		}
		item.WorkOrderID = workOrderID.String
		item.LastError = lastError.String

		switch item.Status {
		case "PENDING":
			// Idempotent retry: already queued for retry.
			out = item
			return nil
		case "FAILED", "DEAD_LETTER":
		default:
			return notifdomain.ErrNotificationNotRetryable
		}

		updatedPayload := "{}"
		if len(rawPayload) > 0 {
			var env outboxPayloadEnvelope
			if json.Unmarshal(rawPayload, &env) == nil {
				env.Status = string(outbox.StatusPending)
				// The retry gets a new message id; late callbacks for the old one must not match.
				env.ProviderMessageID = ""
				if b, mErr := json.Marshal(env); mErr == nil {
					updatedPayload = string(b)
				}
			}
		}

		ts := now.UTC()
		if err := tx.Exec(ctx, `
			UPDATE notification_outbox
			SET status = 'PENDING',
				last_error = NULL,
				next_attempt_at = $2,
				updated_at = $2,
				payload_json = $3::jsonb,
				delivery_status = NULL,
				delivery_updated_at = NULL
			WHERE id = $1
		`, item.ID, ts, updatedPayload); err != nil {
			return fmt.Errorf("reset notification outbox job to pending: %w", err)
		}

		item.Status = "PENDING"
		item.LastError = ""
		item.NextAttemptAt = ts
		item.UpdatedAt = ts
		out = item
		return nil
	})
	if err != nil {
		return notifdomain.NotificationFeedItem{}, err
	}
	return out, nil
}

// DismissFailed marks failed messages as skipped by staff: one, or all when notificationID is empty.
func (r *OutboxRepo) DismissFailed(ctx context.Context, organizationID, notificationID, actorUserID string, now time.Time) (int, error) {
	if notificationID != "" && !uuidRegex.MatchString(notificationID) {
		return 0, notifdomain.ErrNotificationNotFound
	}
	count := 0
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `
			WITH dismissed AS (
				UPDATE notification_outbox
				SET status = 'SKIPPED', reviewed_by = $2, reviewed_at = $3, updated_at = $3,
					payload_json = jsonb_set(payload_json, '{status}', '"SKIPPED"')
				WHERE status IN ('FAILED', 'DEAD_LETTER') AND ($1::text = '' OR id::text = $1::text)
				RETURNING 1
			) SELECT COUNT(*) FROM dismissed`, strings.ToLower(notificationID), nullableUUID(actorUserID), now.UTC()).Scan(&count)
	})
	if err != nil {
		return 0, fmt.Errorf("dismiss failed notifications: %w", err)
	}
	if notificationID != "" && count == 0 {
		return 0, notifdomain.ErrNotificationNotFound
	}
	return count, nil
}

func scanNotificationFeedItem(row tenant.Row) (notifdomain.NotificationFeedItem, error) {
	var (
		item        notifdomain.NotificationFeedItem
		workOrderID sql.NullString
		lastError   sql.NullString
	)
	if err := row.Scan(
		&item.ID,
		&item.EventType,
		&item.Channel,
		&workOrderID,
		&item.WorkOrderReferenceID,
		&item.RecipientE164,
		&item.Status,
		&item.AttemptCount,
		&lastError,
		&item.NextAttemptAt,
		&item.CreatedAt,
		&item.UpdatedAt,
	); err != nil {
		return notifdomain.NotificationFeedItem{}, err
	}
	item.WorkOrderID = workOrderID.String
	item.LastError = lastError.String
	item.NextAttemptAt = item.NextAttemptAt.UTC()
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}
