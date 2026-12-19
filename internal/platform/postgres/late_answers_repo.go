package postgres

import (
	"context"
	"fmt"
	"time"

	woapp "github.com/tevvit/tevvit-backend/internal/modules/workorders/application"
	wodomain "github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

// LateAnswerRepo stores customers' second, different answers in each shop's tenant schema.
type LateAnswerRepo struct {
	starter      tenant.TxStarter
	schemaLookup schemaLookupFunc
}

var _ woapp.LateAnswerStore = (*LateAnswerRepo)(nil)

// NewLateAnswerRepo constructs a LateAnswerRepo.
func NewLateAnswerRepo(starter tenant.TxStarter, schemaLookup func(ctx context.Context, organizationID string) (string, error)) *LateAnswerRepo {
	return &LateAnswerRepo{starter: starter, schemaLookup: schemaLookup}
}

// RecordLateAnswer implements woapp.LateAnswerStore.
func (r *LateAnswerRepo) RecordLateAnswer(ctx context.Context, organizationID, workOrderID, quotationID string, answer wodomain.QuotationDecision, sourceKey string, at time.Time) (bool, error) {
	created := false
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var id string
		err := tx.QueryRow(ctx, `
INSERT INTO work_order_late_answers AS a (work_order_id, quotation_id, answer, source_key, answered_at)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (work_order_id) DO UPDATE
SET quotation_id = EXCLUDED.quotation_id, answer = EXCLUDED.answer, source_key = EXCLUDED.source_key,
    answered_at = EXCLUDED.answered_at, resolved_at = NULL, resolved_by = NULL
WHERE (a.resolved_at IS NOT NULL OR a.quotation_id <> EXCLUDED.quotation_id OR a.answer <> EXCLUDED.answer)
  AND (EXCLUDED.source_key = '' OR a.source_key <> EXCLUDED.source_key)
RETURNING a.work_order_id::text`, workOrderID, quotationID, string(answer), sourceKey, at.UTC()).Scan(&id)
		if isNoRows(err) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("record late answer: %w", err)
		}
		created = true
		return nil
	})
	return created, err
}

// ListOpenLateAnswers implements woapp.LateAnswerStore. An alert disappears by itself once the
// price it is about was replaced or the order is finished.
func (r *LateAnswerRepo) ListOpenLateAnswers(ctx context.Context, organizationID string) ([]woapp.LateAnswer, error) {
	var out []woapp.LateAnswer
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		rows, err := tx.Query(ctx, `
SELECT a.work_order_id::text, w.reference_id, w.item_name, COALESCE(c.full_name, ''), COALESCE(c.phone_e164, ''),
       a.answer, q.total_minor, q.currency_code, a.answered_at
FROM work_order_late_answers a
JOIN work_orders w ON w.id = a.work_order_id
JOIN quotations q ON q.id = a.quotation_id
LEFT JOIN customers c ON c.id = w.customer_id
WHERE a.resolved_at IS NULL
  AND w.status NOT IN ('DELIVERED', 'CLOSED', 'CANCELLED', 'RETURN_PENDING', 'SERVICE_NOT_POSSIBLE')
  AND ((a.answer = 'REJECTED' AND q.status = 'APPROVED')
    OR (a.answer = 'APPROVED' AND q.status = 'REJECTED'
        AND NOT EXISTS (SELECT 1 FROM quotations n WHERE n.work_order_id = q.work_order_id AND n.version > q.version)))
ORDER BY a.answered_at DESC LIMIT 100`)
		if err != nil {
			return fmt.Errorf("list late answers: %w", err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var a woapp.LateAnswer
			var answer string
			if err := rows.Scan(&a.WorkOrderID, &a.ReferenceID, &a.ItemName, &a.CustomerName, &a.CustomerPhone,
				&answer, &a.AmountMinor, &a.Currency, &a.AnsweredAt); err != nil {
				return err
			}
			a.Answer = wodomain.QuotationDecision(answer)
			out = append(out, a)
		}
		return rows.Err()
	})
	return out, err
}

// ResolveLateAnswer implements woapp.LateAnswerStore.
func (r *LateAnswerRepo) ResolveLateAnswer(ctx context.Context, organizationID, workOrderID, actorUserID string, at time.Time) error {
	if !uuidRegex.MatchString(workOrderID) {
		return woapp.ErrLateAnswerNotFound
	}
	return withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		var id string
		err := tx.QueryRow(ctx, `
UPDATE work_order_late_answers SET resolved_at = $2, resolved_by = $3
WHERE work_order_id = $1 AND resolved_at IS NULL
RETURNING work_order_id::text`, workOrderID, at.UTC(), nullableUUID(actorUserID)).Scan(&id)
		if isNoRows(err) {
			return woapp.ErrLateAnswerNotFound
		}
		return err
	})
}
