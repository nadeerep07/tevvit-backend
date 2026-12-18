package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/platformops"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

// PlatformOpsRepo serves the HQ overview, cross-shop invoices, system health and announcements.
type PlatformOpsRepo struct {
	db *sql.DB
	// maxShopScan bounds the per-shop (tenant schema) queries used by overview usage and health.
	maxShopScan int
}

// NewPlatformOpsRepo constructs a PlatformOpsRepo.
func NewPlatformOpsRepo(db *sql.DB) (*PlatformOpsRepo, error) {
	if db == nil {
		return nil, errors.New("postgres platform ops repo requires non-nil *sql.DB")
	}
	return &PlatformOpsRepo{db: db, maxShopScan: 500}, nil
}

var _ platformops.Store = (*PlatformOpsRepo)(nil)

const currentAgreementsCTE = `
WITH cur AS (
    SELECT DISTINCT ON (organization_id) *
    FROM platform.subscription_agreements
    ORDER BY organization_id, version DESC
)`

// Overview implements platformops.Store.
func (r *PlatformOpsRepo) Overview(ctx context.Context, now time.Time) (platformops.Overview, error) {
	var ov platformops.Overview
	ov.GeneratedAt = now.UTC()
	o := &ov.Organizations
	if err := r.db.QueryRowContext(ctx, `
SELECT COUNT(*),
       COUNT(*) FILTER (WHERE status = 'ACTIVE'),
       COUNT(*) FILTER (WHERE status = 'PROVISIONING'),
       COUNT(*) FILTER (WHERE status = 'SUSPENDED'),
       COUNT(*) FILTER (WHERE status = 'ARCHIVED'),
       COUNT(*) FILTER (WHERE provisioning_status = 'FAILED'),
       COUNT(*) FILTER (WHERE created_at >= $1)
FROM platform.organizations`, now.Add(-30*24*time.Hour)).Scan(
		&o.Total, &o.Active, &o.Provisioning, &o.Suspended, &o.Archived, &o.ProvisioningFailed, &o.New30d); err != nil {
		return ov, fmt.Errorf("overview organizations: %w", err)
	}

	var err error
	if ov.SubscriptionStatus, err = r.counts(ctx, currentAgreementsCTE+`
SELECT cur.status, COUNT(*) FROM cur
JOIN platform.organizations o ON o.id = cur.organization_id AND o.status <> 'ARCHIVED'
GROUP BY cur.status ORDER BY cur.status`); err != nil {
		return ov, fmt.Errorf("overview subscriptions: %w", err)
	}

	rows, err := r.db.QueryContext(ctx, currentAgreementsCTE+`
SELECT cur.currency_code,
       SUM(CASE cur.billing_interval
             WHEN 'MONTHLY' THEN cur.recurring_price_minor
             WHEN 'QUARTERLY' THEN cur.recurring_price_minor / 3
             ELSE cur.recurring_price_minor / 12 END)::bigint,
       COUNT(*)
FROM cur JOIN platform.organizations o ON o.id = cur.organization_id AND o.status = 'ACTIVE'
WHERE cur.status IN ('ACTIVE', 'PAYMENT_DUE', 'GRACE_PERIOD')
GROUP BY cur.currency_code ORDER BY cur.currency_code`)
	if err != nil {
		return ov, fmt.Errorf("overview mrr: %w", err)
	}
	for rows.Next() {
		var m platformops.MoneyByCurrency
		if err := rows.Scan(&m.Currency, &m.AmountMinor, &m.Count); err != nil {
			rows.Close()
			return ov, err
		}
		ov.MRR = append(ov.MRR, m)
	}
	rows.Close()

	rows, err = r.db.QueryContext(ctx, `
SELECT currency,
       SUM(balance_due_minor)::bigint,
       COALESCE(SUM(balance_due_minor) FILTER (WHERE due_at < $1), 0)::bigint,
       COUNT(*) FILTER (WHERE due_at < $1)
FROM platform.saas_invoices
WHERE balance_due_minor > 0 AND status NOT IN ('DRAFT', 'VOID')
GROUP BY currency ORDER BY currency`, now)
	if err != nil {
		return ov, fmt.Errorf("overview receivables: %w", err)
	}
	for rows.Next() {
		var m platformops.MoneyByCurrency
		if err := rows.Scan(&m.Currency, &m.AmountMinor, &m.SecondaryMinor, &m.Count); err != nil {
			rows.Close()
			return ov, err
		}
		ov.Receivables = append(ov.Receivables, m)
	}
	rows.Close()

	if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM platform.saas_payment_submissions WHERE status = 'PENDING_VERIFICATION'`).Scan(&ov.PaymentReportsPending); err != nil {
		return ov, fmt.Errorf("overview payment reports: %w", err)
	}

	if ov.EndingSoon, err = r.orgRefs(ctx, currentAgreementsCTE+`
SELECT o.id::text, o.business_name, cur.status, cur.billing_interval, cur.current_period_end
FROM cur JOIN platform.organizations o ON o.id = cur.organization_id AND o.status = 'ACTIVE'
WHERE cur.current_period_end BETWEEN $1 AND $2
  AND cur.status NOT IN ('CANCELLED', 'EXPIRED')
ORDER BY cur.current_period_end LIMIT 10`, now, now.Add(14*24*time.Hour)); err != nil {
		return ov, fmt.Errorf("overview ending soon: %w", err)
	}

	if ov.NeedsAttention, err = r.orgRefs(ctx, currentAgreementsCTE+`
SELECT o.id::text, o.business_name, o.status,
       CASE
         WHEN o.provisioning_status = 'FAILED' THEN 'Setup failed'
         WHEN cur.id IS NULL THEN 'No subscription'
         WHEN cur.status = 'PAYMENT_DUE' THEN 'Payment due'
         WHEN cur.status = 'GRACE_PERIOD' THEN 'In grace period'
         WHEN cur.status = 'EXPIRED' THEN 'Subscription expired'
         ELSE 'Period ended'
       END,
       COALESCE(cur.current_period_end, o.updated_at)
FROM platform.organizations o
LEFT JOIN cur ON cur.organization_id = o.id
WHERE o.status <> 'ARCHIVED' AND (
      o.provisioning_status = 'FAILED'
   OR (o.status = 'ACTIVE' AND cur.id IS NULL)
   OR (o.status = 'ACTIVE' AND cur.status IN ('PAYMENT_DUE', 'GRACE_PERIOD', 'EXPIRED'))
   OR (o.status = 'ACTIVE' AND cur.status IN ('ACTIVE', 'TRIAL') AND cur.current_period_end < $1))
ORDER BY 5 NULLS LAST LIMIT 15`, now); err != nil {
		return ov, fmt.Errorf("overview attention: %w", err)
	}

	if ov.RecentOrganizations, err = r.orgRefs(ctx, `
SELECT id::text, business_name, status, country_code, created_at
FROM platform.organizations ORDER BY created_at DESC LIMIT 5`); err != nil {
		return ov, fmt.Errorf("overview recent: %w", err)
	}

	ov.TopShops = r.topShops(ctx, now)
	return ov, nil
}

func (r *PlatformOpsRepo) counts(ctx context.Context, q string, args ...any) ([]platformops.CountByKey, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []platformops.CountByKey{}
	for rows.Next() {
		var c platformops.CountByKey
		if err := rows.Scan(&c.Key, &c.Count); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// orgRefs scans (id, business_name, status, detail, at) rows.
func (r *PlatformOpsRepo) orgRefs(ctx context.Context, q string, args ...any) ([]platformops.OrgRef, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []platformops.OrgRef{}
	for rows.Next() {
		var (
			ref    platformops.OrgRef
			detail sql.NullString
			at     sql.NullTime
		)
		if err := rows.Scan(&ref.ID, &ref.BusinessName, &ref.Status, &detail, &at); err != nil {
			return nil, err
		}
		ref.Detail = detail.String
		if at.Valid {
			t := at.Time.UTC()
			ref.At = &t
		}
		out = append(out, ref)
	}
	return out, rows.Err()
}

type shopSchema struct {
	id, name, schema string
}

func (r *PlatformOpsRepo) readyShops(ctx context.Context) ([]shopSchema, error) {
	rows, err := r.db.QueryContext(ctx, `
SELECT id::text, business_name, schema_name FROM platform.organizations
WHERE status IN ('ACTIVE', 'SUSPENDED') AND provisioning_status = 'READY'
ORDER BY created_at LIMIT $1`, r.maxShopScan)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []shopSchema
	for rows.Next() {
		var s shopSchema
		if err := rows.Scan(&s.id, &s.name, &s.schema); err != nil {
			return nil, err
		}
		if tenant.ValidateSchemaName(s.schema) != nil {
			continue
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// topShops ranks shops by work orders in the last 30 days. Failures are skipped: usage is informative only.
func (r *PlatformOpsRepo) topShops(ctx context.Context, now time.Time) []platformops.ShopUsage {
	shops, err := r.readyShops(ctx)
	if err != nil {
		return []platformops.ShopUsage{}
	}
	staff := map[string]int{}
	if rows, err := r.db.QueryContext(ctx, `
SELECT organization_id::text, COUNT(*) FROM platform.organization_memberships
WHERE status = 'ACTIVE' GROUP BY organization_id`); err == nil {
		for rows.Next() {
			var id string
			var n int
			if rows.Scan(&id, &n) == nil {
				staff[id] = n
			}
		}
		rows.Close()
	}
	usage := make([]platformops.ShopUsage, 0, len(shops))
	since := now.Add(-30 * 24 * time.Hour)
	for _, s := range shops {
		var n int
		// Schema names are validated against ^tenant_[a-f0-9]{8,16}$ before interpolation.
		q := fmt.Sprintf(`SELECT COUNT(*) FROM %q.work_orders WHERE created_at >= $1`, s.schema)
		if err := r.db.QueryRowContext(ctx, q, since).Scan(&n); err != nil {
			continue
		}
		usage = append(usage, platformops.ShopUsage{OrganizationID: s.id, BusinessName: s.name, WorkOrders30d: n, ActiveStaff: staff[s.id]})
	}
	sort.SliceStable(usage, func(i, j int) bool { return usage[i].WorkOrders30d > usage[j].WorkOrders30d })
	if len(usage) > 8 {
		usage = usage[:8]
	}
	return usage
}

// ListInvoices implements platformops.Store.
func (r *PlatformOpsRepo) ListInvoices(ctx context.Context, f platformops.InvoiceFilter, now time.Time) ([]platformops.InvoiceRow, error) {
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	where := []string{"i.status <> 'DRAFT'"}
	args := []any{now}
	add := func(cond string, v any) {
		args = append(args, v)
		where = append(where, strings.ReplaceAll(cond, "?", fmt.Sprintf("$%d", len(args))))
	}
	switch strings.ToUpper(strings.TrimSpace(f.Status)) {
	case "":
	case "OPEN":
		where = append(where, "i.balance_due_minor > 0 AND i.status <> 'VOID'")
	case "OVERDUE":
		where = append(where, "i.balance_due_minor > 0 AND i.status <> 'VOID' AND i.due_at < $1")
	case "ISSUED", "PARTIALLY_PAID", "PAID", "CREDITED", "VOID":
		add("i.status = ?", strings.ToUpper(strings.TrimSpace(f.Status)))
	default:
		return nil, fmt.Errorf("%w: unknown status", platformops.ErrInvalidInput)
	}
	if f.OrganizationID != "" {
		add("i.organization_id = ?::uuid", f.OrganizationID)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		add(`(i.invoice_number ILIKE ? ESCAPE '\' OR o.business_name ILIKE ? ESCAPE '\')`, "%"+escapeLike(q)+"%")
	}
	if f.BeforeCreated != nil && f.BeforeID != "" {
		args = append(args, *f.BeforeCreated, f.BeforeID)
		where = append(where, fmt.Sprintf("(i.created_at, i.id) < ($%d, $%d::uuid)", len(args)-1, len(args)))
	}
	args = append(args, limit)
	q := fmt.Sprintf(`
SELECT i.id::text, i.invoice_number, i.organization_id::text, o.business_name, i.invoice_type, i.currency,
       i.total_minor, i.paid_minor, i.credited_minor, i.balance_due_minor, i.status,
       COALESCE(i.balance_due_minor > 0 AND i.status <> 'VOID' AND i.due_at < $1, FALSE),
       i.issued_at, i.due_at, i.created_at
FROM platform.saas_invoices i
JOIN platform.organizations o ON o.id = i.organization_id
WHERE %s
ORDER BY i.created_at DESC, i.id DESC
LIMIT $%d`, strings.Join(where, " AND "), len(args))
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list invoices: %w", err)
	}
	defer rows.Close()
	out := []platformops.InvoiceRow{}
	for rows.Next() {
		var (
			row         platformops.InvoiceRow
			issued, due sql.NullTime
		)
		if err := rows.Scan(&row.ID, &row.InvoiceNumber, &row.OrganizationID, &row.BusinessName, &row.InvoiceType, &row.Currency,
			&row.TotalMinor, &row.PaidMinor, &row.CreditedMinor, &row.BalanceMinor, &row.Status, &row.Overdue,
			&issued, &due, &row.CreatedAt); err != nil {
			return nil, err
		}
		if issued.Valid {
			t := issued.Time.UTC()
			row.IssuedAt = &t
		}
		if due.Valid {
			t := due.Time.UTC()
			row.DueAt = &t
		}
		row.CreatedAt = row.CreatedAt.UTC()
		out = append(out, row)
	}
	return out, rows.Err()
}

// Health implements platformops.Store.
func (r *PlatformOpsRepo) Health(ctx context.Context, now time.Time) (platformops.Health, error) {
	h := platformops.Health{CheckedAt: now.UTC(), Problems: []platformops.OutboxProblem{}}
	start := time.Now()
	if err := r.db.PingContext(ctx); err != nil {
		return h, nil
	}
	h.DatabaseOK = true
	h.DatabaseLatencyMS = time.Since(start).Milliseconds()
	_ = r.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0)::bigint FROM platform.schema_migrations`).Scan(&h.PlatformMigration)

	var err error
	if h.TenantVersions, err = r.counts(ctx, `
SELECT schema_version::text, COUNT(*) FROM platform.organizations
WHERE provisioning_status = 'READY' AND status <> 'ARCHIVED'
GROUP BY schema_version ORDER BY schema_version`); err != nil {
		return h, fmt.Errorf("health tenant versions: %w", err)
	}
	if h.ProvisioningFails, err = r.orgRefs(ctx, `
SELECT id::text, business_name, status, 'Setup failed', updated_at
FROM platform.organizations WHERE provisioning_status = 'FAILED' ORDER BY updated_at DESC LIMIT 20`); err != nil {
		return h, fmt.Errorf("health provisioning: %w", err)
	}

	shops, err := r.readyShops(ctx)
	if err != nil {
		return h, fmt.Errorf("health shops: %w", err)
	}
	totals := map[string]int{}
	stuckBefore := now.Add(-15 * time.Minute)
	for _, s := range shops {
		h.ShopsChecked++
		// Schema names are validated against ^tenant_[a-f0-9]{8,16}$ before interpolation.
		rows, err := r.db.QueryContext(ctx, fmt.Sprintf(`
SELECT status, COUNT(*), COUNT(*) FILTER (WHERE status = 'PENDING' AND next_attempt_at < $1)
FROM %q.notification_outbox WHERE created_at >= $2 GROUP BY status`, s.schema), stuckBefore, now.Add(-7*24*time.Hour))
		if err != nil {
			h.ShopsFailed++
			continue
		}
		for rows.Next() {
			var st string
			var n, stuck int
			if rows.Scan(&st, &n, &stuck) == nil {
				totals[st] += n
				h.StuckPending += stuck
				if st == "AWAITING_REVIEW" {
					h.AwaitingReview += n
				}
			}
		}
		rows.Close()
		if len(h.Problems) >= 25 {
			continue
		}
		prow, err := r.db.QueryContext(ctx, fmt.Sprintf(`
SELECT id::text, event_type, channel, status, attempt_count, COALESCE(last_error, ''), updated_at
FROM %q.notification_outbox
WHERE status IN ('FAILED', 'DEAD_LETTER') OR (status = 'PENDING' AND next_attempt_at < $1)
ORDER BY updated_at DESC LIMIT 5`, s.schema), stuckBefore)
		if err != nil {
			continue
		}
		for prow.Next() {
			p := platformops.OutboxProblem{OrganizationID: s.id, BusinessName: s.name}
			if prow.Scan(&p.ID, &p.EventType, &p.Channel, &p.Status, &p.Attempts, &p.LastError, &p.UpdatedAt) == nil {
				if len(p.LastError) > 300 {
					p.LastError = p.LastError[:300]
				}
				p.UpdatedAt = p.UpdatedAt.UTC()
				h.Problems = append(h.Problems, p)
			}
		}
		prow.Close()
	}
	keys := make([]string, 0, len(totals))
	for k := range totals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h.Outbox = make([]platformops.CountByKey, 0, len(keys))
	for _, k := range keys {
		h.Outbox = append(h.Outbox, platformops.CountByKey{Key: k, Count: totals[k]})
	}
	sort.SliceStable(h.Problems, func(i, j int) bool { return h.Problems[i].UpdatedAt.After(h.Problems[j].UpdatedAt) })
	return h, nil
}

const announcementSelect = `
SELECT a.id::text, a.title, a.body, a.severity, COALESCE(a.organization_id::text, ''), COALESCE(o.business_name, ''),
       a.starts_at, a.ends_at, a.created_at, a.ended_at,
       (a.ended_at IS NULL AND a.starts_at <= $1 AND (a.ends_at IS NULL OR a.ends_at > $1))
FROM platform.announcements a
LEFT JOIN platform.organizations o ON o.id = a.organization_id`

func scanAnnouncements(rows *sql.Rows) ([]platformops.Announcement, error) {
	defer rows.Close()
	out := []platformops.Announcement{}
	for rows.Next() {
		var (
			a           platformops.Announcement
			ends, ended sql.NullTime
		)
		if err := rows.Scan(&a.ID, &a.Title, &a.Body, &a.Severity, &a.OrganizationID, &a.BusinessName,
			&a.StartsAt, &ends, &a.CreatedAt, &ended, &a.Live); err != nil {
			return nil, err
		}
		a.StartsAt, a.CreatedAt = a.StartsAt.UTC(), a.CreatedAt.UTC()
		if ends.Valid {
			t := ends.Time.UTC()
			a.EndsAt = &t
		}
		if ended.Valid {
			t := ended.Time.UTC()
			a.EndedAt = &t
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListAnnouncements implements platformops.Store.
func (r *PlatformOpsRepo) ListAnnouncements(ctx context.Context, includeEnded bool, now time.Time) ([]platformops.Announcement, error) {
	q := announcementSelect
	if !includeEnded {
		q += ` WHERE a.ended_at IS NULL AND (a.ends_at IS NULL OR a.ends_at > $1)`
	}
	q += ` ORDER BY a.created_at DESC LIMIT 100`
	rows, err := r.db.QueryContext(ctx, q, now)
	if err != nil {
		return nil, fmt.Errorf("list announcements: %w", err)
	}
	return scanAnnouncements(rows)
}

// CreateAnnouncement implements platformops.Store.
func (r *PlatformOpsRepo) CreateAnnouncement(ctx context.Context, in platformops.NewAnnouncement) (platformops.Announcement, error) {
	id, err := platformNewUUIDv7(time.Now().UTC())
	if err != nil {
		return platformops.Announcement{}, err
	}
	var org, by any
	if in.OrganizationID != "" {
		org = in.OrganizationID
	}
	if in.CreatedBy != "" {
		by = in.CreatedBy
	}
	if _, err := r.db.ExecContext(ctx, `
INSERT INTO platform.announcements (id, title, body, severity, organization_id, starts_at, ends_at, created_by)
VALUES ($1, $2, $3, $4, $5::uuid, $6, $7, $8::uuid)`,
		id, in.Title, in.Body, in.Severity, org, in.StartsAt, in.EndsAt, by); err != nil {
		if strings.Contains(err.Error(), "foreign key") {
			return platformops.Announcement{}, fmt.Errorf("%w: organization not found", platformops.ErrInvalidInput)
		}
		return platformops.Announcement{}, fmt.Errorf("create announcement: %w", err)
	}
	return r.getAnnouncement(ctx, id, time.Now().UTC())
}

func (r *PlatformOpsRepo) getAnnouncement(ctx context.Context, id string, now time.Time) (platformops.Announcement, error) {
	rows, err := r.db.QueryContext(ctx, announcementSelect+` WHERE a.id = $2::uuid`, now, id)
	if err != nil {
		return platformops.Announcement{}, err
	}
	list, err := scanAnnouncements(rows)
	if err != nil {
		return platformops.Announcement{}, err
	}
	if len(list) == 0 {
		return platformops.Announcement{}, platformops.ErrNotFound
	}
	return list[0], nil
}

// EndAnnouncement implements platformops.Store.
func (r *PlatformOpsRepo) EndAnnouncement(ctx context.Context, id, actorUserID string, now time.Time) (platformops.Announcement, error) {
	var by any
	if actorUserID != "" {
		by = actorUserID
	}
	res, err := r.db.ExecContext(ctx, `
UPDATE platform.announcements SET ended_at = $2, ended_by = $3::uuid
WHERE id = $1::uuid AND ended_at IS NULL`, id, now, by)
	if err != nil {
		return platformops.Announcement{}, fmt.Errorf("end announcement: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return platformops.Announcement{}, platformops.ErrNotFound
	}
	return r.getAnnouncement(ctx, id, now)
}

// LiveAnnouncementsFor implements platformops.Store.
func (r *PlatformOpsRepo) LiveAnnouncementsFor(ctx context.Context, organizationID string, now time.Time) ([]platformops.Announcement, error) {
	rows, err := r.db.QueryContext(ctx, announcementSelect+`
WHERE a.ended_at IS NULL AND a.starts_at <= $1 AND (a.ends_at IS NULL OR a.ends_at > $1)
  AND (a.organization_id IS NULL OR a.organization_id = $2::uuid)
ORDER BY CASE a.severity WHEN 'CRITICAL' THEN 0 WHEN 'WARNING' THEN 1 ELSE 2 END, a.starts_at DESC
LIMIT 5`, now, organizationID)
	if err != nil {
		return nil, fmt.Errorf("live announcements: %w", err)
	}
	list, err := scanAnnouncements(rows)
	if err != nil {
		return nil, err
	}
	// The shop never needs the HQ targeting details.
	for i := range list {
		list[i].OrganizationID, list[i].BusinessName = "", ""
	}
	return list, nil
}
