package postgres

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	billingapp "github.com/tevvit/tevvit-backend/internal/modules/billing/application"
	billingdomain "github.com/tevvit/tevvit-backend/internal/modules/billing/domain"
)

var _ billingapp.Repository = (*BillingRepo)(nil)

type BillingRepo struct{ db *sql.DB }

func NewBillingRepo(db *sql.DB) (*BillingRepo, error) {
	if db == nil {
		return nil, errors.New("billing repository requires non-nil database")
	}
	return &BillingRepo{db: db}, nil
}

func (r *BillingRepo) IssueInvoice(ctx context.Context, invoice billingdomain.Invoice) (billingdomain.Invoice, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return billingdomain.Invoice{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockBillingIdempotency(ctx, tx, invoice.IdempotencyKey); err != nil {
		return billingdomain.Invoice{}, err
	}
	if existing, err := scanInvoice(tx.QueryRowContext(ctx, invoiceSelect+` WHERE idempotency_key = $1`, invoice.IdempotencyKey)); err == nil {
		if err := r.loadInvoiceLines(ctx, tx, &existing); err != nil {
			return billingdomain.Invoice{}, err
		}
		if !sameInvoicePayload(existing, invoice) {
			return billingdomain.Invoice{}, billingdomain.ErrDuplicateRequest
		}
		return existing, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return billingdomain.Invoice{}, fmt.Errorf("check invoice idempotency: %w", err)
	}
	if invoice.AgreementID != nil && (invoice.Type == billingdomain.InvoiceSetupFee || invoice.Type == billingdomain.InvoiceRecurring) {
		scope := "setup:" + *invoice.AgreementID
		query := invoiceSelect + ` WHERE invoice_type='SETUP_FEE' AND subscription_agreement_id=$1`
		args := []any{*invoice.AgreementID}
		if invoice.Type == billingdomain.InvoiceRecurring {
			scope = fmt.Sprintf("recurring:%s:%s:%s", *invoice.AgreementID, invoice.ServicePeriodStart.UTC().Format(time.RFC3339Nano), invoice.ServicePeriodEnd.UTC().Format(time.RFC3339Nano))
			query = invoiceSelect + ` WHERE invoice_type='RECURRING' AND subscription_agreement_id=$1 AND service_period_start=$2 AND service_period_end=$3`
			args = append(args, invoice.ServicePeriodStart, invoice.ServicePeriodEnd)
		}
		if err := lockBillingIdempotency(ctx, tx, scope); err != nil {
			return billingdomain.Invoice{}, err
		}
		if existing, err := scanInvoice(tx.QueryRowContext(ctx, query, args...)); err == nil {
			if err := r.loadInvoiceLines(ctx, tx, &existing); err != nil {
				return billingdomain.Invoice{}, err
			}
			if !sameInvoicePayload(existing, invoice) {
				return billingdomain.Invoice{}, billingdomain.ErrDuplicateRequest
			}
			return existing, nil
		} else if !errors.Is(err, sql.ErrNoRows) {
			return billingdomain.Invoice{}, err
		}
	}
	var orgID string
	if err := tx.QueryRowContext(ctx, `SELECT id::text FROM platform.organizations WHERE id = $1`, invoice.OrganizationID).Scan(&orgID); err != nil {
		return billingdomain.Invoice{}, err
	}
	now := invoice.CreatedAt.UTC()
	id, err := platformNewUUIDv7(now)
	if err != nil {
		return billingdomain.Invoice{}, err
	}
	invoice.ID = id
	year := now.Year()
	var seq int64
	err = tx.QueryRowContext(ctx, `INSERT INTO platform.saas_invoice_sequences(invoice_year,last_value) VALUES($1,1) ON CONFLICT(invoice_year) DO UPDATE SET last_value=platform.saas_invoice_sequences.last_value+1 RETURNING last_value`, year).Scan(&seq)
	if err != nil {
		return billingdomain.Invoice{}, fmt.Errorf("allocate invoice number: %w", err)
	}
	invoice.InvoiceNumber = fmt.Sprintf("TVT-INV-%04d-%05d", year, seq)
	issuerJSON, err := json.Marshal(invoice.IssuerSnapshot)
	if err != nil {
		return billingdomain.Invoice{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO platform.saas_invoices (id,invoice_number,organization_id,subscription_agreement_id,agreement_version,invoice_type,currency,subtotal_minor,discount_minor,tax_minor,total_minor,paid_minor,credited_minor,balance_due_minor,status,issued_at,due_at,service_period_start,service_period_end,issuer_snapshot_json,notes,idempotency_key,created_by,created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,0,0,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21)`,
		invoice.ID, invoice.InvoiceNumber, invoice.OrganizationID, invoice.AgreementID, invoice.AgreementVersion,
		string(invoice.Type), invoice.Currency, invoice.SubtotalMinor, invoice.DiscountMinor, invoice.TaxMinor,
		invoice.TotalMinor, string(invoice.Status), invoice.IssuedAt, invoice.DueAt, invoice.ServicePeriodStart,
		invoice.ServicePeriodEnd, string(issuerJSON), invoice.Notes, invoice.IdempotencyKey, nullString(invoice.CreatedBy), now)
	if err != nil {
		return billingdomain.Invoice{}, fmt.Errorf("insert SaaS invoice: %w", err)
	}
	for _, line := range invoice.Lines {
		lineID, err := platformNewUUIDv7(now)
		if err != nil {
			return billingdomain.Invoice{}, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO platform.saas_invoice_line_items(id,invoice_id,description,quantity,unit_price_minor,line_total_minor) VALUES($1,$2,$3,$4,$5,$6)`, lineID, invoice.ID, line.Description, line.Quantity, line.UnitMinor, line.AmountMinor); err != nil {
			return billingdomain.Invoice{}, fmt.Errorf("insert SaaS invoice line: %w", err)
		}
	}
	if err := r.insertInvoiceEvent(ctx, tx, invoice.ID, "ISSUED", invoice.CreatedBy, "", map[string]any{"invoice_number": invoice.InvoiceNumber}); err != nil {
		return billingdomain.Invoice{}, err
	}
	if err := r.audit(ctx, tx, invoice.CreatedBy, invoice.OrganizationID, "saas.invoice.issued", "saas_invoice", invoice.ID, map[string]any{"invoice_number": invoice.InvoiceNumber, "total_minor": invoice.TotalMinor, "currency": invoice.Currency}); err != nil {
		return billingdomain.Invoice{}, err
	}
	if err := tx.Commit(); err != nil {
		return billingdomain.Invoice{}, fmt.Errorf("commit SaaS invoice: %w", err)
	}
	return invoice, nil
}

func sameBillingTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.UTC().Equal(b.UTC())
}
func sameBillingString(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}
func sameBillingInt(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sameInvoicePayload(existing, invoice billingdomain.Invoice) bool {
	if existing.OrganizationID != invoice.OrganizationID || !sameBillingString(existing.AgreementID, invoice.AgreementID) || !sameBillingInt(existing.AgreementVersion, invoice.AgreementVersion) || existing.Type != invoice.Type || existing.Currency != invoice.Currency || existing.SubtotalMinor != invoice.SubtotalMinor || existing.DiscountMinor != invoice.DiscountMinor || existing.TaxMinor != invoice.TaxMinor || existing.TotalMinor != invoice.TotalMinor || existing.Notes != invoice.Notes || !sameBillingTime(existing.DueAt, invoice.DueAt) || !sameBillingTime(existing.ServicePeriodStart, invoice.ServicePeriodStart) || !sameBillingTime(existing.ServicePeriodEnd, invoice.ServicePeriodEnd) || len(existing.Lines) != len(invoice.Lines) {
		return false
	}
	for idx := range existing.Lines {
		if existing.Lines[idx].Description != invoice.Lines[idx].Description || existing.Lines[idx].Quantity != invoice.Lines[idx].Quantity || existing.Lines[idx].UnitMinor != invoice.Lines[idx].UnitMinor {
			return false
		}
	}
	return true
}

func (r *BillingRepo) GetInvoice(ctx context.Context, orgID, id string) (billingdomain.Invoice, error) {
	query := invoiceSelect + ` WHERE id = $1`
	args := []any{id}
	if strings.TrimSpace(orgID) != "" {
		query += ` AND organization_id = $2`
		args = append(args, orgID)
	}
	i, err := scanInvoice(r.db.QueryRowContext(ctx, query, args...))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return billingdomain.Invoice{}, billingdomain.ErrInvoiceNotFound
		}
		return billingdomain.Invoice{}, err
	}
	if err := r.loadInvoiceLines(ctx, r.db, &i); err != nil {
		return billingdomain.Invoice{}, err
	}
	return i, nil
}

func (r *BillingRepo) ListOrganizationInvoices(ctx context.Context, orgID string, limit int) ([]billingdomain.Invoice, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	rows, err := r.db.QueryContext(ctx, invoiceSelect+` WHERE organization_id = $1 ORDER BY created_at DESC,id DESC LIMIT $2`, orgID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]billingdomain.Invoice, 0)
	for rows.Next() {
		inv, err := scanInvoice(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if err := r.loadInvoiceLines(ctx, r.db, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (r *BillingRepo) FindInvoiceByNumber(ctx context.Context, orgID, invoiceNumber string) (billingdomain.Invoice, error) {
	i, err := scanInvoice(r.db.QueryRowContext(ctx, invoiceSelect+` WHERE organization_id=$1 AND invoice_number=$2`, orgID, invoiceNumber))
	if errors.Is(err, sql.ErrNoRows) {
		return billingdomain.Invoice{}, billingdomain.ErrInvoiceNotFound
	}
	if err != nil {
		return billingdomain.Invoice{}, err
	}
	if err := r.loadInvoiceLines(ctx, r.db, &i); err != nil {
		return billingdomain.Invoice{}, err
	}
	return i, nil
}

func (r *BillingRepo) ListLegacyBillingRecords(ctx context.Context, orgID, recordType, status, cursor string, limit int) ([]billingdomain.LegacyBillingRecord, *string, bool, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	var cursorAt any
	var cursorID any
	if cursor != "" {
		at, id, err := decodeBillingCursor(cursor)
		if err != nil {
			return nil, nil, false, err
		}
		cursorAt, cursorID = at, id
	}
	query := `SELECT id::text,organization_id::text,subscription_agreement_id::text,record_type,amount_minor,currency,status,invoice_number,due_at,paid_at,payment_method,payment_reference,notes,COALESCE(recorded_by::text,''),created_at FROM (
		SELECT i.id,i.organization_id,i.subscription_agreement_id,'INVOICE'::text AS record_type,i.total_minor AS amount_minor,i.currency,
		CASE WHEN i.status='PAID' THEN 'PAID' WHEN i.status='CREDITED' THEN 'CREDITED' WHEN i.paid_minor>0 OR i.credited_minor>0 THEN 'PARTIALLY_PAID' WHEN i.status='VOID' THEN 'VOID' ELSE 'ISSUED' END AS status,
		i.invoice_number,i.due_at,NULL::timestamptz AS paid_at,NULL::text AS payment_method,NULL::text AS payment_reference,i.notes, i.created_by AS recorded_by,i.created_at
		FROM platform.saas_invoices i WHERE i.organization_id=$1 AND i.status<>'VOID'
		UNION ALL
		SELECT p.id,p.organization_id,i.subscription_agreement_id,'PAYMENT'::text,p.allocated_invoice_amount_minor,p.invoice_currency,'PAID'::text,
		i.invoice_number,NULL::timestamptz,p.verified_at,p.payment_method_name,p.transaction_reference,''::text,p.verified_by_user_id,p.verified_at
		FROM platform.saas_confirmed_payments p JOIN platform.saas_invoices i ON i.id=p.invoice_id WHERE p.organization_id=$1
		UNION ALL
		SELECT c.id,c.organization_id,i.subscription_agreement_id,'CREDIT_NOTE'::text,c.amount_minor,c.currency,'ISSUED'::text,
		i.invoice_number,NULL::timestamptz,NULL::timestamptz,NULL::text,c.credit_note_number,c.reason,c.created_by,c.created_at
		FROM platform.saas_credit_notes c JOIN platform.saas_invoices i ON i.id=c.invoice_id WHERE c.organization_id=$1
	) records WHERE ($2='' OR record_type=$2) AND ($3='' OR status=$3) AND ($4::timestamptz IS NULL OR created_at < $4 OR (created_at=$4 AND id::text < $5)) ORDER BY created_at DESC,id DESC LIMIT $6`
	rows, err := r.db.QueryContext(ctx, query, orgID, recordType, status, cursorAt, cursorID, limit+1)
	if err != nil {
		return nil, nil, false, err
	}
	defer rows.Close()
	out := make([]billingdomain.LegacyBillingRecord, 0)
	for rows.Next() {
		var rec billingdomain.LegacyBillingRecord
		var agreementID, invoiceNo, method, reference, notes, recordedBy sql.NullString
		var dueAt, paidAt sql.NullTime
		err := rows.Scan(&rec.ID, &rec.OrganizationID, &agreementID, &rec.Type, &rec.AmountMinor, &rec.Currency, &rec.Status, &invoiceNo, &dueAt, &paidAt, &method, &reference, &notes, &recordedBy, &rec.CreatedAt)
		if err != nil {
			return nil, nil, false, err
		}
		if agreementID.Valid {
			rec.AgreementID = &agreementID.String
		}
		rec.InvoiceNumber = invoiceNo.String
		if dueAt.Valid {
			t := dueAt.Time.UTC()
			rec.DueAt = &t
		}
		if paidAt.Valid {
			t := paidAt.Time.UTC()
			rec.PaidAt = &t
		}
		rec.PaymentMethod, rec.PaymentReference, rec.Notes, rec.RecordedBy = method.String, reference.String, notes.String, recordedBy.String
		rec.Currency = strings.TrimSpace(rec.Currency)
		out = append(out, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, false, err
	}
	hasMore := len(out) > limit
	if hasMore {
		out = out[:limit]
	}
	var next *string
	if hasMore && len(out) > 0 {
		encoded := encodeBillingCursor(out[len(out)-1].CreatedAt, out[len(out)-1].ID)
		next = &encoded
	}
	return out, next, hasMore, nil
}

func encodeBillingCursor(at time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(at.UTC().Format(time.RFC3339Nano) + "|" + id))
}
func decodeBillingCursor(value string) (time.Time, string, error) {
	raw, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil {
		return time.Time{}, "", billingdomain.ErrInvalidBilling
	}
	parts := strings.SplitN(string(raw), "|", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[1]) == "" {
		return time.Time{}, "", billingdomain.ErrInvalidBilling
	}
	at, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return time.Time{}, "", billingdomain.ErrInvalidBilling
	}
	return at.UTC(), parts[1], nil
}

const invoiceSelect = `SELECT id::text,invoice_number,organization_id::text,subscription_agreement_id::text,agreement_version,invoice_type,currency,subtotal_minor,discount_minor,tax_minor,total_minor,paid_minor,credited_minor,balance_due_minor,status,issued_at,due_at,service_period_start,service_period_end,issuer_snapshot_json,notes,idempotency_key,COALESCE(created_by::text,''),created_at FROM platform.saas_invoices`

type rowScanner interface{ Scan(...any) error }
type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func scanInvoice(row rowScanner) (billingdomain.Invoice, error) {
	var i billingdomain.Invoice
	var agreementID sql.NullString
	var agreementVersion sql.NullInt64
	var typ, status, currency string
	var issued, due, start, end sql.NullTime
	var issuer []byte
	if err := row.Scan(&i.ID, &i.InvoiceNumber, &i.OrganizationID, &agreementID, &agreementVersion, &typ, &currency, &i.SubtotalMinor, &i.DiscountMinor, &i.TaxMinor, &i.TotalMinor, &i.PaidMinor, &i.CreditedMinor, &i.BalanceDueMinor, &status, &issued, &due, &start, &end, &issuer, &i.Notes, &i.IdempotencyKey, &i.CreatedBy, &i.CreatedAt); err != nil {
		return billingdomain.Invoice{}, err
	}
	i.Type, i.Status, i.Currency = billingdomain.InvoiceType(typ), billingdomain.InvoiceStatus(status), strings.TrimSpace(currency)
	if agreementID.Valid {
		i.AgreementID = &agreementID.String
	}
	if agreementVersion.Valid {
		v := int(agreementVersion.Int64)
		i.AgreementVersion = &v
	}
	if issued.Valid {
		t := issued.Time.UTC()
		i.IssuedAt = &t
	}
	if due.Valid {
		t := due.Time.UTC()
		i.DueAt = &t
	}
	if start.Valid {
		t := start.Time.UTC()
		i.ServicePeriodStart = &t
	}
	if end.Valid {
		t := end.Time.UTC()
		i.ServicePeriodEnd = &t
	}
	if i.Status == billingdomain.InvoiceIssued || i.Status == billingdomain.InvoicePartiallyPaid || i.Status == billingdomain.InvoiceOverdue {
		i.Status = invoiceStatusForBalance(i)
	}
	if err := json.Unmarshal(issuer, &i.IssuerSnapshot); err != nil {
		return billingdomain.Invoice{}, fmt.Errorf("decode invoice issuer snapshot: %w", err)
	}
	return i, nil
}

func (r *BillingRepo) loadInvoiceLines(ctx context.Context, q queryer, invoice *billingdomain.Invoice) error {
	rows, err := q.QueryContext(ctx, `SELECT description,quantity,unit_price_minor,line_total_minor FROM platform.saas_invoice_line_items WHERE invoice_id=$1 ORDER BY id`, invoice.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var line billingdomain.InvoiceLine
		if err := rows.Scan(&line.Description, &line.Quantity, &line.UnitMinor, &line.AmountMinor); err != nil {
			return err
		}
		invoice.Lines = append(invoice.Lines, line)
	}
	return rows.Err()
}

func (r *BillingRepo) RecordConfirmedPayment(ctx context.Context, payment billingdomain.ConfirmedPayment) (billingdomain.ConfirmedPayment, billingdomain.Invoice, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return payment, billingdomain.Invoice{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockBillingIdempotency(ctx, tx, payment.IdempotencyKey); err != nil {
		return payment, billingdomain.Invoice{}, err
	}
	if old, invoice, err := r.paymentByIdempotency(ctx, tx, payment.IdempotencyKey); err == nil {
		if old.OrganizationID != payment.OrganizationID || old.InvoiceID != payment.InvoiceID || old.InvoiceCurrency != payment.InvoiceCurrency || old.AllocatedInvoiceMinor != payment.AllocatedInvoiceMinor || old.OriginalPaymentCurrency != payment.OriginalPaymentCurrency || old.OriginalPaymentMinor != payment.OriginalPaymentMinor || old.SettlementCurrency != payment.SettlementCurrency || old.SettlementMinor != payment.SettlementMinor || old.ExchangeRateDisplay != payment.ExchangeRateDisplay || old.BankFeeMinor != payment.BankFeeMinor || old.ExchangeDifferenceMinor != payment.ExchangeDifferenceMinor || old.PaymentMethodName != payment.PaymentMethodName || old.TransactionReference != payment.TransactionReference {
			return payment, billingdomain.Invoice{}, billingdomain.ErrDuplicateRequest
		}
		return old, invoice, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return payment, billingdomain.Invoice{}, err
	}
	invoice, err := r.lockInvoice(ctx, tx, payment.OrganizationID, payment.InvoiceID)
	if err != nil {
		return payment, billingdomain.Invoice{}, err
	}
	if err := validatePaymentForInvoice(payment, invoice); err != nil {
		return payment, billingdomain.Invoice{}, err
	}
	payment, invoice, err = r.insertPaymentTx(ctx, tx, payment, invoice)
	if err != nil {
		return payment, invoice, err
	}
	if err := tx.Commit(); err != nil {
		return payment, billingdomain.Invoice{}, err
	}
	return payment, invoice, nil
}

func (r *BillingRepo) CreatePaymentSubmission(ctx context.Context, p billingdomain.PaymentSubmission) (billingdomain.PaymentSubmission, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockBillingIdempotency(ctx, tx, p.IdempotencyKey); err != nil {
		return p, err
	}
	var id string
	err = tx.QueryRowContext(ctx, `SELECT id::text FROM platform.saas_payment_submissions WHERE idempotency_key=$1`, p.IdempotencyKey).Scan(&id)
	if err == nil {
		old, loadErr := r.loadSubmission(ctx, tx, id)
		if loadErr != nil {
			return p, loadErr
		}
		if old.OrganizationID != p.OrganizationID || old.InvoiceID != p.InvoiceID || old.ReportedAmountMinor != p.ReportedAmountMinor || old.ReportedCurrency != p.ReportedCurrency || old.PaymentMethodName != p.PaymentMethodName || old.TransactionReference != p.TransactionReference || !old.PaymentDate.Equal(p.PaymentDate) || old.Notes != p.Notes {
			return p, billingdomain.ErrDuplicateRequest
		}
		return old, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return p, err
	}
	inv, err := r.lockInvoice(ctx, tx, p.OrganizationID, p.InvoiceID)
	if err != nil {
		return p, err
	}
	if inv.BalanceDueMinor <= 0 || inv.Status == billingdomain.InvoiceVoid {
		return p, billingdomain.ErrInsufficientBalance
	}
	if p.ReportedCurrency != inv.Currency { /* reporting a different settlement currency is allowed; verification must record FX */
	}
	p.ID, err = platformNewUUIDv7(p.CreatedAt)
	if err != nil {
		return p, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO platform.saas_payment_submissions(id,organization_id,invoice_id,reported_amount_minor,reported_currency,payment_method_name,transaction_reference,payment_date,notes,status,submitted_by_user_id,idempotency_key,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, p.ID, p.OrganizationID, p.InvoiceID, p.ReportedAmountMinor, p.ReportedCurrency, p.PaymentMethodName, p.TransactionReference, p.PaymentDate, p.Notes, string(p.Status), p.SubmittedBy, p.IdempotencyKey, p.CreatedAt)
	if err != nil {
		return p, fmt.Errorf("create payment report: %w", err)
	}
	if err := r.audit(ctx, tx, p.SubmittedBy, p.OrganizationID, "saas.payment_report.submitted", "saas_payment_submission", p.ID, map[string]any{"amount_minor": p.ReportedAmountMinor, "currency": p.ReportedCurrency}); err != nil {
		return p, err
	}
	if err := tx.Commit(); err != nil {
		return p, err
	}
	return p, nil
}

func (r *BillingRepo) ListPaymentSubmissions(ctx context.Context, status string, limit int) ([]billingdomain.PaymentSubmission, error) {
	if limit < 1 || limit > 100 {
		limit = 50
	}
	query := `SELECT id::text FROM platform.saas_payment_submissions`
	args := []any{}
	if strings.TrimSpace(status) != "" {
		query += ` WHERE status=$1`
		args = append(args, status)
	}
	query += fmt.Sprintf(` ORDER BY created_at DESC,id DESC LIMIT $%d`, len(args)+1)
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]billingdomain.PaymentSubmission, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		p, err := r.loadSubmission(ctx, r.db, id)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (r *BillingRepo) VerifyPaymentSubmission(ctx context.Context, submissionID string, p billingdomain.ConfirmedPayment) (billingdomain.ConfirmedPayment, billingdomain.Invoice, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return p, billingdomain.Invoice{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var sub billingdomain.PaymentSubmission
	var status string
	err = tx.QueryRowContext(ctx, `SELECT id::text,organization_id::text,invoice_id::text,reported_amount_minor,reported_currency,payment_method_name,transaction_reference,payment_date,status,idempotency_key FROM platform.saas_payment_submissions WHERE id=$1 FOR UPDATE`, submissionID).Scan(&sub.ID, &sub.OrganizationID, &sub.InvoiceID, &sub.ReportedAmountMinor, &sub.ReportedCurrency, &sub.PaymentMethodName, &sub.TransactionReference, &sub.PaymentDate, &status, &sub.IdempotencyKey)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return p, billingdomain.Invoice{}, billingdomain.ErrPaymentNotFound
		}
		return p, billingdomain.Invoice{}, err
	}
	if status == string(billingdomain.SubmissionVerified) {
		old, invoice, err := r.paymentBySubmission(ctx, tx, submissionID)
		if err != nil {
			return p, billingdomain.Invoice{}, err
		}
		return old, invoice, nil
	}
	if status != string(billingdomain.SubmissionPending) {
		return p, billingdomain.Invoice{}, billingdomain.ErrImmutableRecord
	}
	invoice, err := r.lockInvoice(ctx, tx, sub.OrganizationID, sub.InvoiceID)
	if err != nil {
		return p, billingdomain.Invoice{}, err
	}
	p.OrganizationID, p.InvoiceID, p.SubmissionID = sub.OrganizationID, sub.InvoiceID, &sub.ID
	if strings.TrimSpace(p.TransactionReference) == "" {
		p.TransactionReference = sub.TransactionReference
	}
	if strings.TrimSpace(p.PaymentMethodName) == "" {
		p.PaymentMethodName = sub.PaymentMethodName
	}
	if strings.TrimSpace(p.OriginalPaymentCurrency) == "" {
		p.OriginalPaymentCurrency = sub.ReportedCurrency
	}
	if p.OriginalPaymentMinor <= 0 {
		p.OriginalPaymentMinor = sub.ReportedAmountMinor
	}
	if p.InvoiceCurrency == "" {
		p.InvoiceCurrency = invoice.Currency
	}
	if p.SettlementCurrency == "" {
		p.SettlementCurrency = p.OriginalPaymentCurrency
	}
	if p.SettlementMinor == 0 {
		p.SettlementMinor = p.OriginalPaymentMinor
	}
	if p.AllocatedInvoiceMinor == 0 && p.InvoiceCurrency == p.OriginalPaymentCurrency {
		p.AllocatedInvoiceMinor = p.OriginalPaymentMinor
	}
	if err := validatePaymentForInvoice(p, invoice); err != nil {
		return p, billingdomain.Invoice{}, err
	}
	p, invoice, err = r.insertPaymentTx(ctx, tx, p, invoice)
	if err != nil {
		return p, invoice, err
	}
	_, err = tx.ExecContext(ctx, `UPDATE platform.saas_payment_submissions SET status='VERIFIED',reviewed_by_user_id=$2,reviewed_at=$3 WHERE id=$1`, submissionID, p.VerifiedBy, p.VerifiedAt)
	if err != nil {
		return p, invoice, err
	}
	if err := r.audit(ctx, tx, p.VerifiedBy, sub.OrganizationID, "saas.payment_report.verified", "saas_payment_submission", submissionID, map[string]any{"payment_id": p.ID, "receipt_number": p.ReceiptNumber}); err != nil {
		return p, invoice, err
	}
	if err := tx.Commit(); err != nil {
		return p, billingdomain.Invoice{}, err
	}
	return p, invoice, nil
}

func (r *BillingRepo) RejectPaymentSubmission(ctx context.Context, id, actor, reason string, at time.Time) (billingdomain.PaymentSubmission, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return billingdomain.PaymentSubmission{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var orgID string
	var status string
	err = tx.QueryRowContext(ctx, `SELECT organization_id::text,status FROM platform.saas_payment_submissions WHERE id=$1 FOR UPDATE`, id).Scan(&orgID, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return billingdomain.PaymentSubmission{}, billingdomain.ErrPaymentNotFound
	}
	if err != nil {
		return billingdomain.PaymentSubmission{}, err
	}
	if status != string(billingdomain.SubmissionPending) {
		return billingdomain.PaymentSubmission{}, billingdomain.ErrImmutableRecord
	}
	_, err = tx.ExecContext(ctx, `UPDATE platform.saas_payment_submissions SET status='REJECTED',reviewed_by_user_id=$2,reviewed_at=$3,rejection_reason=$4 WHERE id=$1`, id, actor, at, reason)
	if err != nil {
		return billingdomain.PaymentSubmission{}, err
	}
	if err := r.audit(ctx, tx, actor, orgID, "saas.payment_report.rejected", "saas_payment_submission", id, map[string]any{"reason": reason}); err != nil {
		return billingdomain.PaymentSubmission{}, err
	}
	if err := tx.Commit(); err != nil {
		return billingdomain.PaymentSubmission{}, err
	}
	return billingdomain.PaymentSubmission{ID: id, OrganizationID: orgID, Status: billingdomain.SubmissionRejected, ReviewedBy: actor, ReviewedAt: &at, RejectionReason: reason}, nil
}

func (r *BillingRepo) CreateCreditNote(ctx context.Context, c billingdomain.CreditNote) (billingdomain.CreditNote, billingdomain.Invoice, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return c, billingdomain.Invoice{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if err := lockBillingIdempotency(ctx, tx, c.IdempotencyKey); err != nil {
		return c, billingdomain.Invoice{}, err
	}
	if old, inv, err := r.creditByIdempotency(ctx, tx, c.IdempotencyKey); err == nil {
		if old.OrganizationID != c.OrganizationID || old.InvoiceID != c.InvoiceID || old.AmountMinor != c.AmountMinor || old.Currency != c.Currency || old.Reason != c.Reason {
			return c, billingdomain.Invoice{}, billingdomain.ErrDuplicateRequest
		}
		return old, inv, nil
	} else if !errors.Is(err, sql.ErrNoRows) {
		return c, billingdomain.Invoice{}, err
	}
	inv, err := r.lockInvoice(ctx, tx, c.OrganizationID, c.InvoiceID)
	if err != nil {
		return c, billingdomain.Invoice{}, err
	}
	if c.Currency != inv.Currency || c.AmountMinor > inv.BalanceDueMinor {
		return c, billingdomain.Invoice{}, billingdomain.ErrInsufficientBalance
	}
	year := c.CreatedAt.Year()
	var seq int64
	err = tx.QueryRowContext(ctx, `INSERT INTO platform.saas_credit_note_sequences(credit_year,last_value) VALUES($1,1) ON CONFLICT(credit_year) DO UPDATE SET last_value=platform.saas_credit_note_sequences.last_value+1 RETURNING last_value`, year).Scan(&seq)
	if err != nil {
		return c, billingdomain.Invoice{}, err
	}
	c.ID, err = platformNewUUIDv7(c.CreatedAt)
	if err != nil {
		return c, billingdomain.Invoice{}, err
	}
	c.CreditNoteNumber = fmt.Sprintf("TVT-CN-%04d-%05d", year, seq)
	_, err = tx.ExecContext(ctx, `INSERT INTO platform.saas_credit_notes(id,credit_note_number,invoice_id,organization_id,amount_minor,currency,reason,created_by,created_at,idempotency_key) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, c.ID, c.CreditNoteNumber, c.InvoiceID, c.OrganizationID, c.AmountMinor, c.Currency, c.Reason, c.CreatedBy, c.CreatedAt, c.IdempotencyKey)
	if err != nil {
		return c, billingdomain.Invoice{}, err
	}
	inv.CreditedMinor += c.AmountMinor
	inv.BalanceDueMinor -= c.AmountMinor
	status := invoiceStatusForBalance(inv)
	_, err = tx.ExecContext(ctx, `UPDATE platform.saas_invoices SET credited_minor=$2,balance_due_minor=$3,status=$4 WHERE id=$1`, inv.ID, inv.CreditedMinor, inv.BalanceDueMinor, string(status))
	if err != nil {
		return c, billingdomain.Invoice{}, err
	}
	inv.Status = status
	if err := r.insertInvoiceEvent(ctx, tx, inv.ID, "CREDIT_NOTE_CREATED", c.CreatedBy, c.Reason, map[string]any{"credit_note_id": c.ID, "amount_minor": c.AmountMinor}); err != nil {
		return c, billingdomain.Invoice{}, err
	}
	if err := r.audit(ctx, tx, c.CreatedBy, c.OrganizationID, "saas.credit_note.created", "saas_credit_note", c.ID, map[string]any{"amount_minor": c.AmountMinor, "currency": c.Currency}); err != nil {
		return c, billingdomain.Invoice{}, err
	}
	if err := tx.Commit(); err != nil {
		return c, billingdomain.Invoice{}, err
	}
	return c, inv, nil
}

func (r *BillingRepo) GetIssuerProfile(ctx context.Context) (billingdomain.IssuerProfile, error) {
	var p billingdomain.IssuerProfile
	err := r.db.QueryRowContext(ctx, `SELECT id::text,trading_name,COALESCE(legal_provider_name,''),COALESCE(business_address,''),COALESCE(contact_email,''),COALESCE(contact_phone,''),COALESCE(registration_id,''),COALESCE(tax_registration_id,''),tax_treatment,is_test_mode,is_active,updated_at,COALESCE(updated_by::text,'') FROM platform.billing_issuer_profiles WHERE is_active=TRUE LIMIT 1`).Scan(&p.ID, &p.TradingName, &p.LegalProvider, &p.BusinessAddress, &p.ContactEmail, &p.ContactPhone, &p.RegistrationID, &p.TaxRegistration, &p.TaxTreatment, &p.TestMode, &p.Active, &p.UpdatedAt, &p.UpdatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return billingdomain.IssuerProfile{TradingName: "Tevvit", TaxTreatment: "NONE", TestMode: true}, nil
	}
	return p, err
}

func (r *BillingRepo) UpdateIssuerProfile(ctx context.Context, p billingdomain.IssuerProfile) (billingdomain.IssuerProfile, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer func() { _ = tx.Rollback() }()
	if p.ID == "" {
		p.ID, err = platformNewUUIDv7(p.UpdatedAt)
		if err != nil {
			return p, err
		}
	}
	if _, err = tx.ExecContext(ctx, `UPDATE platform.billing_issuer_profiles SET is_active=FALSE WHERE is_active=TRUE`); err != nil {
		return p, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO platform.billing_issuer_profiles(id,trading_name,legal_provider_name,business_address,contact_email,contact_phone,registration_id,tax_registration_id,tax_treatment,is_test_mode,is_active,updated_by,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,TRUE,$11,$12,$12)`, p.ID, p.TradingName, nullable(p.LegalProvider), nullable(p.BusinessAddress), nullable(p.ContactEmail), nullable(p.ContactPhone), nullable(p.RegistrationID), nullable(p.TaxRegistration), p.TaxTreatment, p.TestMode, p.UpdatedBy, p.UpdatedAt)
	if err != nil {
		return p, err
	}
	if err := r.audit(ctx, tx, p.UpdatedBy, "", "saas.billing_issuer.updated", "billing_issuer_profile", p.ID, map[string]any{"trading_name": p.TradingName, "test_mode": p.TestMode}); err != nil {
		return p, err
	}
	if err := tx.Commit(); err != nil {
		return p, err
	}
	p.Active = true
	return p, nil
}

func (r *BillingRepo) ListPaymentInstructions(ctx context.Context, orgID *string) ([]billingdomain.PaymentInstructions, error) {
	query := `SELECT id::text,organization_id::text,method_name,beneficiary_name,bank_name,account_details,swift_bic,supported_currencies,reference_instructions,additional_guidance,is_active FROM platform.payment_instruction_methods WHERE is_active=TRUE`
	var rows *sql.Rows
	var err error
	if orgID == nil {
		query += ` AND organization_id IS NULL`
		rows, err = r.db.QueryContext(ctx, query)
	} else {
		query += ` AND (organization_id IS NULL OR organization_id=$1) ORDER BY organization_id NULLS FIRST`
		rows, err = r.db.QueryContext(ctx, query, *orgID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanInstructions(rows)
}

func (r *BillingRepo) SavePaymentInstructions(ctx context.Context, p billingdomain.PaymentInstructions, actor string) (billingdomain.PaymentInstructions, error) {
	if p.ID == "" {
		id, err := platformNewUUIDv7(time.Now().UTC())
		if err != nil {
			return p, err
		}
		p.ID = id
	}
	array := "{" + strings.Join(p.SupportedCurrencies, ",") + "}"
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return p, err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.ExecContext(ctx, `INSERT INTO platform.payment_instruction_methods(id,organization_id,method_name,beneficiary_name,bank_name,account_details,swift_bic,supported_currencies,reference_instructions,additional_guidance,is_active,created_by,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8::char(3)[],$9,$10,$11,$12,$12) ON CONFLICT(id) DO UPDATE SET organization_id=EXCLUDED.organization_id,method_name=EXCLUDED.method_name,beneficiary_name=EXCLUDED.beneficiary_name,bank_name=EXCLUDED.bank_name,account_details=EXCLUDED.account_details,swift_bic=EXCLUDED.swift_bic,supported_currencies=EXCLUDED.supported_currencies,reference_instructions=EXCLUDED.reference_instructions,additional_guidance=EXCLUDED.additional_guidance,is_active=EXCLUDED.is_active,updated_by=EXCLUDED.updated_by,updated_at=NOW()`, p.ID, p.OrganizationID, p.MethodName, p.BeneficiaryName, p.BankName, p.AccountDetails, p.SWIFTBIC, array, p.ReferenceInstructions, p.AdditionalGuidance, p.Active, actor)
	if err != nil {
		return p, err
	}
	if err := r.audit(ctx, tx, actor, ptrString(p.OrganizationID), "saas.payment_instructions.saved", "payment_instruction_method", p.ID, map[string]any{"method_name": p.MethodName}); err != nil {
		return p, err
	}
	if err := tx.Commit(); err != nil {
		return p, err
	}
	return p, nil
}

func (r *BillingRepo) Summarize(ctx context.Context, from, to time.Time) ([]billingdomain.CurrencySummary, error) {
	rows, err := r.db.QueryContext(ctx, `WITH issued AS (SELECT currency,SUM(total_minor) AS amount FROM platform.saas_invoices WHERE status<>'VOID' AND issued_at >= $1 AND issued_at < $2 GROUP BY currency), collected AS (SELECT settlement_currency AS currency,SUM(settlement_amount_minor) AS amount FROM platform.saas_confirmed_payments WHERE verified_at >= $1 AND verified_at < $2 GROUP BY settlement_currency), outstanding AS (SELECT currency,SUM(balance_due_minor) AS amount FROM platform.saas_invoices WHERE status<>'VOID' AND issued_at < $2 GROUP BY currency), credited AS (SELECT currency,SUM(amount_minor) AS amount FROM platform.saas_credit_notes WHERE created_at >= $1 AND created_at < $2 GROUP BY currency), currencies AS (SELECT currency FROM issued UNION SELECT currency FROM collected UNION SELECT currency FROM outstanding UNION SELECT currency FROM credited) SELECT c.currency,COALESCE(i.amount,0),COALESCE(p.amount,0),COALESCE(o.amount,0),COALESCE(n.amount,0) FROM currencies c LEFT JOIN issued i USING(currency) LEFT JOIN collected p USING(currency) LEFT JOIN outstanding o USING(currency) LEFT JOIN credited n USING(currency) ORDER BY c.currency`, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]billingdomain.CurrencySummary, 0)
	for rows.Next() {
		var s billingdomain.CurrencySummary
		if err := rows.Scan(&s.Currency, &s.InvoicedMinor, &s.CollectedMinor, &s.OutstandingMinor, &s.CreditedMinor); err != nil {
			return nil, err
		}
		s.Currency = strings.TrimSpace(s.Currency)
		out = append(out, s)
	}
	return out, rows.Err()
}

func (r *BillingRepo) lockInvoice(ctx context.Context, tx *sql.Tx, orgID, id string) (billingdomain.Invoice, error) {
	i, err := scanInvoice(tx.QueryRowContext(ctx, invoiceSelect+` WHERE id=$1 AND organization_id=$2 FOR UPDATE`, id, orgID))
	if errors.Is(err, sql.ErrNoRows) {
		return billingdomain.Invoice{}, billingdomain.ErrInvoiceNotFound
	}
	if err != nil {
		return billingdomain.Invoice{}, err
	}
	return i, nil
}

func lockBillingIdempotency(ctx context.Context, tx *sql.Tx, key string) error {
	if strings.TrimSpace(key) == "" {
		return billingdomain.ErrInvalidBilling
	}
	_, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, key)
	return err
}

func validatePaymentForInvoice(p billingdomain.ConfirmedPayment, i billingdomain.Invoice) error {
	if p.OrganizationID != i.OrganizationID || p.InvoiceID != i.ID || p.InvoiceCurrency != i.Currency || p.InvoiceCurrency != p.OriginalPaymentCurrency && strings.TrimSpace(p.ExchangeRateDisplay) == "" {
		return billingdomain.ErrInvalidBilling
	}
	if p.AllocatedInvoiceMinor <= 0 || p.AllocatedInvoiceMinor > i.BalanceDueMinor {
		return billingdomain.ErrInsufficientBalance
	}
	return p.Validate()
}

func (r *BillingRepo) insertPaymentTx(ctx context.Context, tx *sql.Tx, p billingdomain.ConfirmedPayment, i billingdomain.Invoice) (billingdomain.ConfirmedPayment, billingdomain.Invoice, error) {
	if p.ID == "" {
		id, err := platformNewUUIDv7(p.VerifiedAt)
		if err != nil {
			return p, i, err
		}
		p.ID = id
	}
	var seq int64
	year := p.VerifiedAt.Year()
	if err := tx.QueryRowContext(ctx, `INSERT INTO platform.saas_receipt_sequences(receipt_year,last_value) VALUES($1,1) ON CONFLICT(receipt_year) DO UPDATE SET last_value=platform.saas_receipt_sequences.last_value+1 RETURNING last_value`, year).Scan(&seq); err != nil {
		return p, i, err
	}
	p.ReceiptNumber = fmt.Sprintf("TVT-RCP-%04d-%05d", year, seq)
	_, err := tx.ExecContext(ctx, `INSERT INTO platform.saas_confirmed_payments(id,organization_id,invoice_id,submission_id,invoice_currency,allocated_invoice_amount_minor,original_payment_currency,original_payment_amount_minor,settlement_currency,settlement_amount_minor,exchange_rate_display,bank_fee_minor,exchange_difference_minor,provider,payment_method_name,transaction_reference,receipt_number,verified_by_user_id,verified_at,idempotency_key) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,'manual_external',$14,$15,$16,$17,$18,$19)`, p.ID, p.OrganizationID, p.InvoiceID, p.SubmissionID, p.InvoiceCurrency, p.AllocatedInvoiceMinor, p.OriginalPaymentCurrency, p.OriginalPaymentMinor, p.SettlementCurrency, p.SettlementMinor, p.ExchangeRateDisplay, p.BankFeeMinor, p.ExchangeDifferenceMinor, p.PaymentMethodName, p.TransactionReference, p.ReceiptNumber, p.VerifiedBy, p.VerifiedAt, p.IdempotencyKey)
	if err != nil {
		return p, i, err
	}
	allocID, err := platformNewUUIDv7(p.VerifiedAt)
	if err != nil {
		return p, i, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO platform.saas_payment_allocations(id,payment_id,invoice_id,invoice_currency,allocated_invoice_amount_minor,original_payment_currency,original_payment_amount_minor,settlement_currency,settlement_amount_minor,exchange_rate_display,bank_fee_minor,exchange_difference_minor) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, allocID, p.ID, p.InvoiceID, p.InvoiceCurrency, p.AllocatedInvoiceMinor, p.OriginalPaymentCurrency, p.OriginalPaymentMinor, p.SettlementCurrency, p.SettlementMinor, p.ExchangeRateDisplay, p.BankFeeMinor, p.ExchangeDifferenceMinor)
	if err != nil {
		return p, i, err
	}
	i.PaidMinor += p.AllocatedInvoiceMinor
	i.BalanceDueMinor -= p.AllocatedInvoiceMinor
	i.Status = invoiceStatusForBalance(i)
	_, err = tx.ExecContext(ctx, `UPDATE platform.saas_invoices SET paid_minor=$2,balance_due_minor=$3,status=$4 WHERE id=$1`, i.ID, i.PaidMinor, i.BalanceDueMinor, string(i.Status))
	if err != nil {
		return p, i, err
	}
	if err := r.insertInvoiceEvent(ctx, tx, i.ID, "PAYMENT_CONFIRMED", p.VerifiedBy, "", map[string]any{"payment_id": p.ID, "receipt_number": p.ReceiptNumber, "allocated_minor": p.AllocatedInvoiceMinor}); err != nil {
		return p, i, err
	}
	if err := r.audit(ctx, tx, p.VerifiedBy, p.OrganizationID, "saas.payment.confirmed", "saas_confirmed_payment", p.ID, map[string]any{"invoice_id": i.ID, "allocated_minor": p.AllocatedInvoiceMinor, "currency": p.InvoiceCurrency, "receipt_number": p.ReceiptNumber}); err != nil {
		return p, i, err
	}
	return p, i, nil
}

func invoiceStatusForBalance(i billingdomain.Invoice) billingdomain.InvoiceStatus {
	if i.BalanceDueMinor == 0 {
		if i.PaidMinor == 0 && i.CreditedMinor > 0 {
			return billingdomain.InvoiceCredited
		}
		return billingdomain.InvoicePaid
	}
	if i.PaidMinor+i.CreditedMinor > 0 {
		return billingdomain.InvoicePartiallyPaid
	}
	if i.DueAt != nil && i.DueAt.Before(time.Now().UTC()) {
		return billingdomain.InvoiceOverdue
	}
	return billingdomain.InvoiceIssued
}

func (r *BillingRepo) insertInvoiceEvent(ctx context.Context, tx *sql.Tx, id, event, actor, reason string, data any) error {
	eventID, err := platformNewUUIDv7(time.Now().UTC())
	if err != nil {
		return err
	}
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO platform.saas_invoice_events(id,invoice_id,event_type,actor_user_id,reason,event_json) VALUES($1,$2,$3,$4,$5,$6)`, eventID, id, event, nullString(actor), reason, string(b))
	return err
}
func (r *BillingRepo) audit(ctx context.Context, q interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, actor, orgID, action, resource, id string, data any) error {
	if strings.TrimSpace(actor) == "" {
		return nil
	}
	auditID, err := platformNewUUIDv7(time.Now().UTC())
	if err != nil {
		return err
	}
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	_, err = q.ExecContext(ctx, `INSERT INTO platform.audit_logs(id,actor_user_id,actor_audience,action,target_organization_id,target_resource_type,target_resource_id,after_json,result) VALUES($1,$2,'platform_admin',$3,$4,$5,$6,$7,'SUCCESS')`, auditID, actor, nullString(action), nullString(orgID), nullString(resource), nullString(id), string(b))
	return err
}

func (r *BillingRepo) paymentByIdempotency(ctx context.Context, tx *sql.Tx, key string) (billingdomain.ConfirmedPayment, billingdomain.Invoice, error) {
	var p billingdomain.ConfirmedPayment
	err := tx.QueryRowContext(ctx, `SELECT id::text,organization_id::text,invoice_id::text,invoice_currency,allocated_invoice_amount_minor,original_payment_currency,original_payment_amount_minor,settlement_currency,settlement_amount_minor,exchange_rate_display,bank_fee_minor,exchange_difference_minor,provider,payment_method_name,transaction_reference,receipt_number,verified_by_user_id::text,verified_at,idempotency_key FROM platform.saas_confirmed_payments WHERE idempotency_key=$1`, key).Scan(&p.ID, &p.OrganizationID, &p.InvoiceID, &p.InvoiceCurrency, &p.AllocatedInvoiceMinor, &p.OriginalPaymentCurrency, &p.OriginalPaymentMinor, &p.SettlementCurrency, &p.SettlementMinor, &p.ExchangeRateDisplay, &p.BankFeeMinor, &p.ExchangeDifferenceMinor, &p.Provider, &p.PaymentMethodName, &p.TransactionReference, &p.ReceiptNumber, &p.VerifiedBy, &p.VerifiedAt, &p.IdempotencyKey)
	if err != nil {
		return p, billingdomain.Invoice{}, err
	}
	i, err := r.lockInvoice(ctx, tx, p.OrganizationID, p.InvoiceID)
	return p, i, err
}
func (r *BillingRepo) paymentBySubmission(ctx context.Context, tx *sql.Tx, id string) (billingdomain.ConfirmedPayment, billingdomain.Invoice, error) {
	var p billingdomain.ConfirmedPayment
	err := tx.QueryRowContext(ctx, `SELECT id::text,organization_id::text,invoice_id::text,invoice_currency,allocated_invoice_amount_minor,original_payment_currency,original_payment_amount_minor,settlement_currency,settlement_amount_minor,exchange_rate_display,bank_fee_minor,exchange_difference_minor,provider,payment_method_name,transaction_reference,receipt_number,verified_by_user_id::text,verified_at,idempotency_key FROM platform.saas_confirmed_payments WHERE submission_id=$1`, id).Scan(&p.ID, &p.OrganizationID, &p.InvoiceID, &p.InvoiceCurrency, &p.AllocatedInvoiceMinor, &p.OriginalPaymentCurrency, &p.OriginalPaymentMinor, &p.SettlementCurrency, &p.SettlementMinor, &p.ExchangeRateDisplay, &p.BankFeeMinor, &p.ExchangeDifferenceMinor, &p.Provider, &p.PaymentMethodName, &p.TransactionReference, &p.ReceiptNumber, &p.VerifiedBy, &p.VerifiedAt, &p.IdempotencyKey)
	if err != nil {
		return p, billingdomain.Invoice{}, err
	}
	i, err := r.lockInvoice(ctx, tx, p.OrganizationID, p.InvoiceID)
	return p, i, err
}
func (r *BillingRepo) creditByIdempotency(ctx context.Context, tx *sql.Tx, key string) (billingdomain.CreditNote, billingdomain.Invoice, error) {
	var c billingdomain.CreditNote
	err := tx.QueryRowContext(ctx, `SELECT id::text,credit_note_number,invoice_id::text,organization_id::text,amount_minor,currency,reason,created_by::text,created_at,idempotency_key FROM platform.saas_credit_notes WHERE idempotency_key=$1`, key).Scan(&c.ID, &c.CreditNoteNumber, &c.InvoiceID, &c.OrganizationID, &c.AmountMinor, &c.Currency, &c.Reason, &c.CreatedBy, &c.CreatedAt, &c.IdempotencyKey)
	if err != nil {
		return c, billingdomain.Invoice{}, err
	}
	i, err := r.lockInvoice(ctx, tx, c.OrganizationID, c.InvoiceID)
	return c, i, err
}
func (r *BillingRepo) loadSubmission(ctx context.Context, q queryer, id string) (billingdomain.PaymentSubmission, error) {
	var p billingdomain.PaymentSubmission
	var status string
	err := q.QueryRowContext(ctx, `SELECT id::text,organization_id::text,invoice_id::text,reported_amount_minor,reported_currency,payment_method_name,transaction_reference,payment_date,notes,status,submitted_by_user_id::text,COALESCE(reviewed_by_user_id::text,''),reviewed_at,COALESCE(rejection_reason,''),idempotency_key,created_at FROM platform.saas_payment_submissions WHERE id=$1`, id).Scan(&p.ID, &p.OrganizationID, &p.InvoiceID, &p.ReportedAmountMinor, &p.ReportedCurrency, &p.PaymentMethodName, &p.TransactionReference, &p.PaymentDate, &p.Notes, &status, &p.SubmittedBy, &p.ReviewedBy, &p.ReviewedAt, &p.RejectionReason, &p.IdempotencyKey, &p.CreatedAt)
	p.Status = billingdomain.SubmissionStatus(status)
	return p, err
}
func scanInstructions(rows *sql.Rows) ([]billingdomain.PaymentInstructions, error) {
	out := make([]billingdomain.PaymentInstructions, 0)
	for rows.Next() {
		var p billingdomain.PaymentInstructions
		var org sql.NullString
		var currencies string
		err := rows.Scan(&p.ID, &org, &p.MethodName, &p.BeneficiaryName, &p.BankName, &p.AccountDetails, &p.SWIFTBIC, &currencies, &p.ReferenceInstructions, &p.AdditionalGuidance, &p.Active)
		if err != nil {
			return nil, err
		}
		if org.Valid {
			p.OrganizationID = &org.String
		}
		p.SupportedCurrencies = parsePGArray(currencies)
		out = append(out, p)
	}
	return out, rows.Err()
}
func parsePGArray(value string) []string {
	value = strings.Trim(value, "{}")
	if value == "" {
		return nil
	}
	return strings.Split(value, ",")
}
func nullString(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}
func nullable(s string) any { return nullString(s) }
func ptrString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}
