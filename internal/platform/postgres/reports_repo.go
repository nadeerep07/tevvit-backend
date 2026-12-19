package postgres

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	reportsapp "github.com/tevvit/tevvit-backend/internal/modules/reports/application"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

// ReportsRepo reads report totals inside the tenant's own schema.
type ReportsRepo struct {
	starter      tenant.TxStarter
	schemaLookup schemaLookupFunc
}

// NewReportsRepo constructs a PostgreSQL-backed reports store.
func NewReportsRepo(starter tenant.TxStarter, schemaLookup func(ctx context.Context, organizationID string) (string, error)) *ReportsRepo {
	return &ReportsRepo{starter: starter, schemaLookup: schemaLookup}
}

// keptSale is true for orders whose agreed price still stands: approved or later, and not handed
// back unrepaired.
const keptSale = `w.status IN ('APPROVED_WAITING_FOR_SERVICE', 'SERVICE_IN_PROGRESS', 'READY_FOR_COLLECTION', 'DELIVERED', 'CLOSED')
	AND w.payment_status IN ('UNPAID', 'PARTIALLY_PAID')
	AND NOT EXISTS (SELECT 1 FROM handovers h WHERE h.work_order_id = w.id
		AND h.handover_type IN ('RETURNED_UNREPAIRED', 'RETURNED_REJECTED', 'CANCELLED_RETURN'))`

const balanceMinor = `(COALESCE(w.agreed_amount_minor, 0)
	- COALESCE((SELECT SUM(p.amount_minor) FROM payments p WHERE p.work_order_id = w.id), 0))::bigint`

func queryRows(ctx context.Context, tx tenant.Tx, scan func(tenant.Row) error, query string, args ...any) error {
	rows, err := tx.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Sales implements reports/application.Store.
func (r *ReportsRepo) Sales(ctx context.Context, organizationID string, q reportsapp.SalesQuery) (reportsapp.SalesData, error) {
	var out reportsapp.SalesData
	total := func() reportsapp.Total { return reportsapp.Total{Amount: reportsapp.Money{Currency: q.Currency}} }
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		if err := queryRows(ctx, tx, func(row tenant.Row) error {
			m := reportsapp.MethodTotal{Total: total()}
			if err := row.Scan(&m.Method, &m.Amount.AmountMinor, &m.Payments); err != nil {
				return err
			}
			out.ByMethod = append(out.ByMethod, m)
			return nil
		}, `SELECT method, SUM(amount_minor)::bigint, COUNT(*) FROM payments
			WHERE currency_code = $1 AND recorded_at >= $2 AND recorded_at < $3
			GROUP BY method ORDER BY 2 DESC, 1`, q.Currency, q.From.UTC(), q.Until.UTC()); err != nil {
			return fmt.Errorf("sales by method: %w", err)
		}

		if err := queryRows(ctx, tx, func(row tenant.Row) error {
			d := reportsapp.DayTotal{Total: total()}
			if err := row.Scan(&d.Date, &d.Amount.AmountMinor, &d.Payments); err != nil {
				return err
			}
			out.ByDay = append(out.ByDay, d)
			return nil
		}, `SELECT to_char(recorded_at AT TIME ZONE $4::text, 'YYYY-MM-DD'), SUM(amount_minor)::bigint, COUNT(*) FROM payments
			WHERE currency_code = $1 AND recorded_at >= $2 AND recorded_at < $3
			GROUP BY 1 ORDER BY 1`, q.Currency, q.From.UTC(), q.Until.UTC(), q.Timezone); err != nil {
			return fmt.Errorf("sales by day: %w", err)
		}

		out.Today, out.ThisWeek, out.ThisMonth = total(), total(), total()
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(SUM(amount_minor) FILTER (WHERE recorded_at >= $2), 0)::bigint, COUNT(*) FILTER (WHERE recorded_at >= $2),
				COALESCE(SUM(amount_minor) FILTER (WHERE recorded_at >= $3), 0)::bigint, COUNT(*) FILTER (WHERE recorded_at >= $3),
				COALESCE(SUM(amount_minor) FILTER (WHERE recorded_at >= $4), 0)::bigint, COUNT(*) FILTER (WHERE recorded_at >= $4)
			FROM payments
			WHERE currency_code = $1 AND recorded_at >= LEAST($3::timestamptz, $4::timestamptz) AND recorded_at < $5`,
			q.Currency, q.TodayStart.UTC(), q.WeekStart.UTC(), q.MonthStart.UTC(), q.Tomorrow.UTC()).Scan(
			&out.Today.Amount.AmountMinor, &out.Today.Payments,
			&out.ThisWeek.Amount.AmountMinor, &out.ThisWeek.Payments,
			&out.ThisMonth.Amount.AmountMinor, &out.ThisMonth.Payments); err != nil {
			return fmt.Errorf("sales summary: %w", err)
		}

		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM payments WHERE currency_code <> $1 AND recorded_at >= $2 AND recorded_at < $3`,
			q.Currency, q.From.UTC(), q.Until.UTC()).Scan(&out.OtherCurrencyPayments); err != nil {
			return fmt.Errorf("payments in other currencies: %w", err)
		}

		out.Outstanding.Amount.Currency = q.Currency
		if err := tx.QueryRow(ctx, `
			SELECT COALESCE(SUM(b.balance), 0)::bigint, COUNT(*) FROM (
				SELECT `+balanceMinor+` AS balance FROM work_orders w WHERE w.currency_code = $1 AND `+keptSale+`
			) b WHERE b.balance > 0`, q.Currency).Scan(&out.Outstanding.Amount.AmountMinor, &out.Outstanding.Orders); err != nil {
			return fmt.Errorf("outstanding balances: %w", err)
		}

		if q.PaymentRows <= 0 {
			return nil
		}
		out.Payments = []reportsapp.PaymentRow{}
		if err := queryRows(ctx, tx, func(row tenant.Row) error {
			p := reportsapp.PaymentRow{}
			if err := row.Scan(&p.RecordedAt, &p.WorkOrderRef, &p.CustomerName, &p.ItemName, &p.Method, &p.Reference, &p.Amount.AmountMinor); err != nil {
				return err
			}
			p.Amount.Currency = q.Currency
			out.Payments = append(out.Payments, p)
			return nil
		}, `SELECT p.recorded_at, w.reference_id, c.full_name, w.item_name, p.method, COALESCE(p.reference, ''), p.amount_minor
			FROM payments p JOIN work_orders w ON w.id = p.work_order_id JOIN customers c ON c.id = w.customer_id
			WHERE p.currency_code = $1 AND p.recorded_at >= $2 AND p.recorded_at < $3
			ORDER BY p.recorded_at, p.id LIMIT $4`, q.Currency, q.From.UTC(), q.Until.UTC(), q.PaymentRows); err != nil {
			return fmt.Errorf("payment rows: %w", err)
		}
		return nil
	})
	return out, err
}

// NeedsAttention implements reports/application.Store.
func (r *ReportsRepo) NeedsAttention(ctx context.Context, organizationID string, q reportsapp.AttentionQuery) (reportsapp.AttentionReport, error) {
	out := reportsapp.AttentionReport{
		Counts: map[string]int{
			reportsapp.ReasonLate: 0, reportsapp.ReasonQuotationWaiting: 0,
			reportsapp.ReasonNotCollected: 0, reportsapp.ReasonUnpaid: 0,
		},
		Items: []reportsapp.AttentionItem{},
	}
	err := withTenantTx(ctx, r.starter, r.schemaLookup, organizationID, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM work_orders WHERE status NOT IN ('DELIVERED', 'CLOSED', 'CANCELLED')`).Scan(&out.ActiveOrders); err != nil {
			return fmt.Errorf("count active orders: %w", err)
		}
		return queryRows(ctx, tx, func(row tenant.Row) error {
			var (
				it       reportsapp.AttentionItem
				promised sql.NullString
				count    int
			)
			if err := row.Scan(&it.WorkOrderID, &it.ReferenceID, &it.CustomerName, &it.CustomerPhone, &it.ItemName, &it.Status,
				&it.Reason, &promised, &it.Since, &it.BalanceDue.AmountMinor, &it.BalanceDue.Currency, &count); err != nil {
				return fmt.Errorf("scan order needing attention: %w", err)
			}
			if promised.Valid {
				it.PromisedOn = &promised.String
			}
			it.BalanceDue.Currency = strings.TrimSpace(it.BalanceDue.Currency)
			if it.BalanceDue.AmountMinor < 0 {
				it.BalanceDue.AmountMinor = 0
			}
			out.Counts[it.Reason] = count
			out.Items = append(out.Items, it)
			return nil
		}, `
			WITH orders AS (
				SELECT w.*, `+balanceMinor+` AS balance, (`+keptSale+`) AS kept_sale,
					COALESCE((SELECT MAX(qt.created_at) FROM quotations qt WHERE qt.work_order_id = w.id AND qt.status = 'SENT'), w.status_changed_at) AS quoted_at
				FROM work_orders w
				WHERE w.status <> 'CANCELLED'
			), flagged AS (
				SELECT o.*,
					CASE
						WHEN o.status IN ('RECEIVED', 'UNDER_INSPECTION', 'AWAITING_CUSTOMER_APPROVAL', 'APPROVED_WAITING_FOR_SERVICE', 'SERVICE_IN_PROGRESS')
							AND o.promised_on < $1::text::date THEN 'LATE'
						WHEN o.status = 'AWAITING_CUSTOMER_APPROVAL' AND o.quoted_at < $2 THEN 'QUOTATION_WAITING'
						WHEN o.status IN ('READY_FOR_COLLECTION', 'RETURN_PENDING') AND o.status_changed_at < $3 THEN 'NOT_COLLECTED'
						WHEN o.status IN ('DELIVERED', 'CLOSED') AND o.kept_sale AND o.balance > 0 THEN 'UNPAID'
					END AS reason
				FROM orders o
			), dated AS (
				SELECT f.*, CASE f.reason WHEN 'LATE' THEN f.promised_on::timestamp AT TIME ZONE 'UTC'
					WHEN 'QUOTATION_WAITING' THEN f.quoted_at ELSE f.status_changed_at END AS since
				FROM flagged f WHERE f.reason IS NOT NULL
			), ranked AS (
				SELECT d.*, ROW_NUMBER() OVER (PARTITION BY d.reason ORDER BY d.since, d.id) AS position,
					COUNT(*) OVER (PARTITION BY d.reason) AS reason_count
				FROM dated d
			)
			SELECT r.id::text, r.reference_id, c.full_name, c.phone_e164, r.item_name, r.status, r.reason,
				to_char(r.promised_on, 'YYYY-MM-DD'), r.since, CASE WHEN r.kept_sale THEN r.balance ELSE 0 END, r.currency_code, r.reason_count
			FROM ranked r JOIN customers c ON c.id = r.customer_id
			WHERE r.position <= $4
			ORDER BY CASE r.reason WHEN 'LATE' THEN 1 WHEN 'QUOTATION_WAITING' THEN 2 WHEN 'NOT_COLLECTED' THEN 3 ELSE 4 END, r.position
		`, q.Today, q.QuotationsBefore.UTC(), q.CollectedBefore.UTC(), q.LimitPerReason)
	})
	if err != nil {
		return reportsapp.AttentionReport{}, err
	}
	return out, nil
}
