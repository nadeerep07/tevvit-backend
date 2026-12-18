package transport

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/transport"
	billingapp "github.com/tevvit/tevvit-backend/internal/modules/billing/application"
	billingdocument "github.com/tevvit/tevvit-backend/internal/modules/billing/document"
	billingdomain "github.com/tevvit/tevvit-backend/internal/modules/billing/domain"
	subapp "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/application"
	subdomain "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
)

type Handler struct {
	Service       *billingapp.Service
	Subscriptions *subapp.Service
}

type moneyResponse struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
}
type lineResponse struct {
	Description string        `json:"description"`
	Quantity    int64         `json:"quantity"`
	UnitPrice   moneyResponse `json:"unit_price"`
	LineTotal   moneyResponse `json:"line_total"`
}
type invoiceResponse struct {
	ID               string                      `json:"id"`
	InvoiceNumber    string                      `json:"invoice_number"`
	OrganizationID   string                      `json:"organization_id"`
	AgreementID      *string                     `json:"subscription_agreement_id"`
	AgreementVersion *int                        `json:"agreement_version"`
	Type             billingdomain.InvoiceType   `json:"invoice_type"`
	Currency         string                      `json:"currency"`
	Subtotal         moneyResponse               `json:"subtotal"`
	Discount         moneyResponse               `json:"discount"`
	Tax              moneyResponse               `json:"tax"`
	Total            moneyResponse               `json:"total"`
	Paid             moneyResponse               `json:"paid"`
	Credited         moneyResponse               `json:"credited"`
	BalanceDue       moneyResponse               `json:"balance_due"`
	Status           billingdomain.InvoiceStatus `json:"status"`
	IssuedAt         *time.Time                  `json:"issued_at"`
	DueAt            *time.Time                  `json:"due_at"`
	PeriodStart      *time.Time                  `json:"service_period_start"`
	PeriodEnd        *time.Time                  `json:"service_period_end"`
	Lines            []lineResponse              `json:"line_items"`
	Notes            string                      `json:"notes"`
	CreatedAt        time.Time                   `json:"created_at"`
}

type issueInvoiceRequest struct {
	AgreementID   *string                   `json:"subscription_agreement_id"`
	Type          billingdomain.InvoiceType `json:"invoice_type"`
	Currency      string                    `json:"currency"`
	Lines         []lineRequest             `json:"line_items"`
	DiscountMinor int64                     `json:"discount_minor"`
	TaxMinor      int64                     `json:"tax_minor"`
	DueAt         string                    `json:"due_at"`
	PeriodStart   string                    `json:"service_period_start"`
	PeriodEnd     string                    `json:"service_period_end"`
	Notes         string                    `json:"notes"`
}
type lineRequest struct {
	Description    string `json:"description"`
	Quantity       int64  `json:"quantity"`
	UnitPriceMinor int64  `json:"unit_price_minor"`
}
type reportPaymentRequest struct {
	AmountMinor          int64  `json:"reported_amount_minor"`
	Currency             string `json:"reported_currency"`
	Method               string `json:"payment_method_name"`
	TransactionReference string `json:"transaction_reference"`
	PaymentDate          string `json:"payment_date"`
	Notes                string `json:"notes"`
}
type confirmedPaymentRequest struct {
	AllocatedMinor     int64  `json:"allocated_invoice_amount_minor"`
	OriginalCurrency   string `json:"original_payment_currency"`
	OriginalMinor      int64  `json:"original_payment_amount_minor"`
	SettlementCurrency string `json:"settlement_currency"`
	SettlementMinor    int64  `json:"settlement_amount_minor"`
	ExchangeRate       string `json:"exchange_rate_display"`
	BankFeeMinor       int64  `json:"bank_fee_minor"`
	ExchangeDifference int64  `json:"exchange_difference_minor"`
	Method             string `json:"payment_method_name"`
	Reference          string `json:"transaction_reference"`
}
type creditRequest struct {
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
	Reason      string `json:"reason"`
}
type rejectRequest struct {
	Reason string `json:"reason"`
}

// ListLegacyBillingRecords keeps the original platform billing-record contract
// backed by the immutable invoice, payment, and credit-note ledgers.
func (h Handler) ListLegacyBillingRecords(w http.ResponseWriter, r *http.Request) {
	if h.unavailable(w, r) {
		return
	}
	items, nextCursor, hasMore, err := h.Service.ListLegacyBillingRecords(r.Context(), r.PathValue("id"), r.URL.Query().Get("record_type"), r.URL.Query().Get("status"), r.URL.Query().Get("cursor"), limit(r))
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		out = append(out, map[string]any{"id": item.ID, "organization_id": item.OrganizationID, "subscription_agreement_id": item.AgreementID, "record_type": item.Type, "amount": moneyResponse{AmountMinor: item.AmountMinor, Currency: item.Currency}, "status": item.Status, "invoice_number": item.InvoiceNumber, "due_at": item.DueAt, "paid_at": item.PaidAt, "payment_method": item.PaymentMethod, "payment_reference": item.PaymentReference, "notes": item.Notes, "recorded_by": item.RecordedBy, "created_at": item.CreatedAt})
	}
	pageLimit := limit(r)
	if pageLimit < 1 || pageLimit > 100 {
		pageLimit = 50
	}
	writeJSON(w, 200, map[string]any{"items": out, "page": map[string]any{"limit": pageLimit, "has_more": hasMore, "next_cursor": nextCursor}})
}

// CreateLegacyBillingRecord supports the published compatibility endpoint.
// It never fabricates a confirmed payment: a PAYMENT record is accepted only
// as an explicit platform-admin confirmation with an external reference.
func (h Handler) CreateLegacyBillingRecord(w http.ResponseWriter, r *http.Request) {
	id, ok := transport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, 401, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if h.unavailable(w, r) {
		return
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeError(w, r, 400, "IDEMPOTENCY_KEY_REQUIRED", "Idempotency-Key header is required.")
		return
	}
	var req struct {
		AgreementID *string `json:"subscription_agreement_id"`
		Type        string  `json:"record_type"`
		Amount      struct {
			AmountMinor int64  `json:"amount_minor"`
			Currency    string `json:"currency"`
		} `json:"amount"`
		Status        string `json:"status"`
		InvoiceNumber string `json:"invoice_number"`
		DueAt         string `json:"due_at"`
		PaidAt        string `json:"paid_at"`
		PaymentMethod string `json:"payment_method"`
		Reference     string `json:"payment_reference"`
		Notes         string `json:"notes"`
	}
	if !decode(w, r, &req) {
		return
	}
	orgID := r.PathValue("id")
	switch strings.ToUpper(req.Type) {
	case "INVOICE":
		if req.Amount.AmountMinor <= 0 || req.Status != "ISSUED" || strings.TrimSpace(req.InvoiceNumber) != "" {
			writeError(w, r, 400, "INVALID_BILLING_RECORD", "Invoice amount must be positive, status must be ISSUED, and invoice_number is assigned by Tevvit.")
			return
		}
		due, err := parseOptionalTime(req.DueAt)
		if err != nil {
			writeError(w, r, 400, "INVALID_TIMESTAMP", "due_at must be RFC3339.")
			return
		}
		description := strings.TrimSpace(req.Notes)
		if description == "" {
			description = "Manual SaaS charge"
		}
		inv, err := h.Service.IssueInvoice(r.Context(), billingapp.IssueInvoiceInput{OrganizationID: orgID, AgreementID: req.AgreementID, Type: billingdomain.InvoiceManual, Currency: req.Amount.Currency, Lines: []billingdomain.InvoiceLine{{Description: description, Quantity: 1, UnitMinor: req.Amount.AmountMinor}}, DueAt: due, Notes: req.Notes, IdempotencyKey: key, ActorID: id.UserID})
		if err != nil {
			writeBillingError(w, r, err)
			return
		}
		writeJSON(w, 201, legacyBillingRecord(inv.ID, orgID, req.AgreementID, "INVOICE", inv.TotalMinor, inv.Currency, string(inv.Status), inv.InvoiceNumber, inv.DueAt, nil, "", "", inv.Notes, id.UserID, inv.CreatedAt))
	case "PAYMENT":
		if req.Status != "PAID" || req.Amount.AmountMinor <= 0 || strings.TrimSpace(req.Amount.Currency) == "" || strings.TrimSpace(req.InvoiceNumber) == "" || strings.TrimSpace(req.Reference) == "" || strings.TrimSpace(req.PaymentMethod) == "" || strings.TrimSpace(req.PaidAt) == "" {
			writeError(w, r, 400, "INVALID_CONFIRMED_PAYMENT", "Confirmed external payment requires an explicit positive amount, PAID status, invoice number, payment date, method, and reference.")
			return
		}
		inv, err := h.Service.FindInvoiceByNumber(r.Context(), orgID, req.InvoiceNumber)
		if err != nil {
			writeBillingError(w, r, err)
			return
		}
		paidAt, err := time.Parse(time.RFC3339, req.PaidAt)
		if err != nil {
			writeError(w, r, 400, "INVALID_TIMESTAMP", "paid_at must be RFC3339.")
			return
		}
		if !strings.EqualFold(req.Amount.Currency, inv.Currency) {
			writeError(w, r, 400, "CURRENCY_MISMATCH", "Compatibility payment endpoint requires invoice currency; use reconciliation endpoint for FX.")
			return
		}
		amount := req.Amount.AmountMinor
		payment, _, err := h.Service.RecordConfirmedPayment(r.Context(), billingdomain.ConfirmedPayment{OrganizationID: orgID, InvoiceID: inv.ID, InvoiceCurrency: inv.Currency, AllocatedInvoiceMinor: amount, OriginalPaymentCurrency: inv.Currency, OriginalPaymentMinor: amount, SettlementCurrency: inv.Currency, SettlementMinor: amount, PaymentMethodName: req.PaymentMethod, TransactionReference: req.Reference, VerifiedBy: id.UserID, VerifiedAt: paidAt, IdempotencyKey: key})
		if err != nil {
			writeBillingError(w, r, err)
			return
		}
		writeJSON(w, 201, legacyBillingRecord(payment.ID, orgID, inv.AgreementID, "PAYMENT", payment.AllocatedInvoiceMinor, inv.Currency, "PAID", inv.InvoiceNumber, nil, &payment.VerifiedAt, payment.PaymentMethodName, payment.TransactionReference, "", id.UserID, payment.VerifiedAt))
	case "CREDIT_NOTE":
		if req.InvoiceNumber == "" || req.Amount.AmountMinor <= 0 || strings.TrimSpace(req.Amount.Currency) == "" || req.Status != "ISSUED" {
			writeError(w, r, 400, "INVALID_CREDIT_NOTE", "invoice_number is required.")
			return
		}
		inv, err := h.Service.FindInvoiceByNumber(r.Context(), orgID, req.InvoiceNumber)
		if err != nil {
			writeBillingError(w, r, err)
			return
		}
		if !strings.EqualFold(req.Amount.Currency, inv.Currency) {
			writeError(w, r, 400, "CURRENCY_MISMATCH", "Credit note currency must match the invoice currency.")
			return
		}
		cn, updated, err := h.Service.CreditInvoice(r.Context(), billingdomain.CreditNote{OrganizationID: orgID, InvoiceID: inv.ID, Currency: inv.Currency, AmountMinor: req.Amount.AmountMinor, Reason: req.Notes, CreatedBy: id.UserID, IdempotencyKey: key})
		if err != nil {
			writeBillingError(w, r, err)
			return
		}
		_ = updated
		writeJSON(w, 201, legacyBillingRecord(cn.ID, orgID, inv.AgreementID, "CREDIT_NOTE", cn.AmountMinor, cn.Currency, "ISSUED", inv.InvoiceNumber, nil, nil, "", cn.CreditNoteNumber, cn.Reason, id.UserID, cn.CreatedAt))
	default:
		writeError(w, r, 400, "INVALID_BILLING_RECORD", "record_type must be INVOICE, PAYMENT, or CREDIT_NOTE.")
	}
}

func (h Handler) ListOrganizationInvoices(w http.ResponseWriter, r *http.Request) {
	id, ok := transport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, 401, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if h.unavailable(w, r) {
		return
	}
	items, err := h.Service.ListInvoices(r.Context(), id.ActiveOrganizationID, limit(r))
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	out := make([]invoiceResponse, 0, len(items))
	for _, i := range items {
		out = append(out, toInvoiceResponse(i))
	}
	writeJSON(w, 200, map[string]any{"items": out})
}

func (h Handler) GetOrganizationPaymentInstructions(w http.ResponseWriter, r *http.Request) {
	id, ok := transport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, 401, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if h.unavailable(w, r) {
		return
	}
	items, err := h.Service.Instructions(r.Context(), &id.ActiveOrganizationID)
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

func (h Handler) ReportOrganizationPayment(w http.ResponseWriter, r *http.Request) {
	id, ok := transport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, 401, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if h.unavailable(w, r) {
		return
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeError(w, r, 400, "IDEMPOTENCY_KEY_REQUIRED", "Idempotency-Key header is required.")
		return
	}
	var req reportPaymentRequest
	if !decode(w, r, &req) {
		return
	}
	at := time.Time{}
	var err error
	if req.PaymentDate != "" {
		at, err = time.Parse(time.RFC3339, req.PaymentDate)
		if err != nil {
			writeError(w, r, 400, "INVALID_TIMESTAMP", "payment_date must be RFC3339.")
			return
		}
	}
	p, err := h.Service.ReportPayment(r.Context(), billingdomain.PaymentSubmission{OrganizationID: id.ActiveOrganizationID, InvoiceID: r.PathValue("invoice_id"), ReportedAmountMinor: req.AmountMinor, ReportedCurrency: strings.ToUpper(req.Currency), PaymentMethodName: req.Method, TransactionReference: req.TransactionReference, PaymentDate: at, Notes: req.Notes, SubmittedBy: id.UserID, IdempotencyKey: key})
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	writeJSON(w, 201, submissionResponse(p))
}

func (h Handler) GetOrganizationInvoicePDF(w http.ResponseWriter, r *http.Request) {
	id, ok := transport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, 401, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if h.unavailable(w, r) {
		return
	}
	i, err := h.Service.GetInvoice(r.Context(), id.ActiveOrganizationID, r.PathValue("invoice_id"))
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	writePDF(w, i)
}

func (h Handler) ListPlatformInvoices(w http.ResponseWriter, r *http.Request) {
	if h.unavailable(w, r) {
		return
	}
	orgID := strings.TrimSpace(r.PathValue("id"))
	items, err := h.Service.ListInvoices(r.Context(), orgID, limit(r))
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	out := make([]invoiceResponse, 0, len(items))
	for _, i := range items {
		out = append(out, toInvoiceResponse(i))
	}
	writeJSON(w, 200, map[string]any{"items": out})
}

func (h Handler) CreatePlatformInvoice(w http.ResponseWriter, r *http.Request) {
	id, ok := transport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, 401, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if h.unavailable(w, r) {
		return
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeError(w, r, 400, "IDEMPOTENCY_KEY_REQUIRED", "Idempotency-Key header is required.")
		return
	}
	var req issueInvoiceRequest
	if !decode(w, r, &req) {
		return
	}
	orgID := strings.TrimSpace(r.PathValue("id"))
	var inv billingdomain.Invoice
	var err error
	if req.Type == billingdomain.InvoiceRecurring || req.Type == billingdomain.InvoiceSetupFee {
		if h.Subscriptions == nil {
			writeError(w, r, 503, "SUBSCRIPTIONS_UNAVAILABLE", "Subscription agreement service unavailable.")
			return
		}
		ag, e := h.Subscriptions.GetActiveAgreement(r.Context(), orgID)
		if e != nil {
			writeBillingError(w, r, e)
			return
		}
		due, e := parseOptionalTime(req.DueAt)
		if e != nil {
			writeError(w, r, 400, "INVALID_TIMESTAMP", "due_at must be RFC3339.")
			return
		}
		if req.Type == billingdomain.InvoiceSetupFee {
			inv, err = h.Service.IssueSetupFee(r.Context(), ag, due, key, id.UserID)
		} else {
			start, e1 := time.Parse(time.RFC3339, req.PeriodStart)
			end, e2 := time.Parse(time.RFC3339, req.PeriodEnd)
			if e1 != nil || e2 != nil {
				writeError(w, r, 400, "INVALID_TIMESTAMP", "Recurring invoices require RFC3339 service_period_start and service_period_end.")
				return
			}
			dueAt := time.Now().UTC()
			if due != nil {
				dueAt = *due
			}
			inv, err = h.Service.IssueRecurring(r.Context(), ag, start, end, dueAt, key, id.UserID)
		}
	} else {
		lines := make([]billingdomain.InvoiceLine, 0, len(req.Lines))
		for _, l := range req.Lines {
			lines = append(lines, billingdomain.InvoiceLine{Description: l.Description, Quantity: l.Quantity, UnitMinor: l.UnitPriceMinor})
		}
		due, e := parseOptionalTime(req.DueAt)
		if e != nil {
			writeError(w, r, 400, "INVALID_TIMESTAMP", "due_at must be RFC3339.")
			return
		}
		start, e := parseOptionalTime(req.PeriodStart)
		if e != nil {
			writeError(w, r, 400, "INVALID_TIMESTAMP", "service_period_start must be RFC3339.")
			return
		}
		end, e := parseOptionalTime(req.PeriodEnd)
		if e != nil {
			writeError(w, r, 400, "INVALID_TIMESTAMP", "service_period_end must be RFC3339.")
			return
		}
		inv, err = h.Service.IssueInvoice(r.Context(), billingapp.IssueInvoiceInput{OrganizationID: orgID, AgreementID: req.AgreementID, Type: req.Type, Currency: req.Currency, Lines: lines, DiscountMinor: req.DiscountMinor, TaxMinor: req.TaxMinor, DueAt: due, PeriodStart: start, PeriodEnd: end, Notes: req.Notes, IdempotencyKey: key, ActorID: id.UserID})
	}
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	writeJSON(w, 201, toInvoiceResponse(inv))
}

func (h Handler) RecordPlatformPayment(w http.ResponseWriter, r *http.Request) {
	id, ok := transport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, 401, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if h.unavailable(w, r) {
		return
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeError(w, r, 400, "IDEMPOTENCY_KEY_REQUIRED", "Idempotency-Key header is required.")
		return
	}
	var req confirmedPaymentRequest
	if !decode(w, r, &req) {
		return
	}
	orgID, invoiceID := r.PathValue("id"), r.PathValue("invoice_id")
	inv, err := h.Service.GetInvoice(r.Context(), orgID, invoiceID)
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	originalCurrency := strings.ToUpper(req.OriginalCurrency)
	if originalCurrency == "" {
		originalCurrency = inv.Currency
	}
	p, inv, err := h.Service.RecordConfirmedPayment(r.Context(), billingdomain.ConfirmedPayment{OrganizationID: orgID, InvoiceID: invoiceID, InvoiceCurrency: inv.Currency, AllocatedInvoiceMinor: req.AllocatedMinor, OriginalPaymentCurrency: originalCurrency, OriginalPaymentMinor: req.OriginalMinor, SettlementCurrency: strings.ToUpper(req.SettlementCurrency), SettlementMinor: req.SettlementMinor, ExchangeRateDisplay: req.ExchangeRate, BankFeeMinor: req.BankFeeMinor, ExchangeDifferenceMinor: req.ExchangeDifference, PaymentMethodName: req.Method, TransactionReference: req.Reference, VerifiedBy: id.UserID, IdempotencyKey: key, Provider: "manual_external"})
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	writeJSON(w, 201, map[string]any{"payment": p, "invoice": toInvoiceResponse(inv)})
}

func (h Handler) ListPaymentSubmissions(w http.ResponseWriter, r *http.Request) {
	if h.unavailable(w, r) {
		return
	}
	items, err := h.Service.ListPaymentSubmissions(r.Context(), r.URL.Query().Get("status"), limit(r))
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	out := make([]any, 0, len(items))
	for _, p := range items {
		out = append(out, submissionResponse(p))
	}
	writeJSON(w, 200, map[string]any{"items": out})
}
func (h Handler) VerifyPaymentSubmission(w http.ResponseWriter, r *http.Request) {
	id, ok := transport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, 401, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if h.unavailable(w, r) {
		return
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeError(w, r, 400, "IDEMPOTENCY_KEY_REQUIRED", "Idempotency-Key header is required.")
		return
	}
	var req confirmedPaymentRequest
	if !decode(w, r, &req) {
		return
	}
	p, invoice, err := h.Service.VerifySubmission(r.Context(), r.PathValue("submission_id"), billingdomain.ConfirmedPayment{InvoiceCurrency: "", AllocatedInvoiceMinor: req.AllocatedMinor, OriginalPaymentCurrency: strings.ToUpper(req.OriginalCurrency), OriginalPaymentMinor: req.OriginalMinor, SettlementCurrency: strings.ToUpper(req.SettlementCurrency), SettlementMinor: req.SettlementMinor, ExchangeRateDisplay: req.ExchangeRate, BankFeeMinor: req.BankFeeMinor, ExchangeDifferenceMinor: req.ExchangeDifference, PaymentMethodName: req.Method, TransactionReference: req.Reference, VerifiedBy: id.UserID, IdempotencyKey: key})
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"payment": p, "invoice": toInvoiceResponse(invoice)})
}
func (h Handler) RejectPaymentSubmission(w http.ResponseWriter, r *http.Request) {
	id, ok := transport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, 401, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if h.unavailable(w, r) {
		return
	}
	var req rejectRequest
	if !decode(w, r, &req) {
		return
	}
	p, err := h.Service.RejectSubmission(r.Context(), r.PathValue("submission_id"), id.UserID, req.Reason)
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	writeJSON(w, 200, submissionResponse(p))
}
func (h Handler) CreateCreditNote(w http.ResponseWriter, r *http.Request) {
	id, ok := transport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, 401, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if h.unavailable(w, r) {
		return
	}
	key := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if key == "" {
		writeError(w, r, 400, "IDEMPOTENCY_KEY_REQUIRED", "Idempotency-Key header is required.")
		return
	}
	var req creditRequest
	if !decode(w, r, &req) {
		return
	}
	invoice, err := h.Service.GetInvoice(r.Context(), r.PathValue("id"), r.PathValue("invoice_id"))
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	c, updated, err := h.Service.CreditInvoice(r.Context(), billingdomain.CreditNote{InvoiceID: invoice.ID, OrganizationID: invoice.OrganizationID, AmountMinor: req.AmountMinor, Currency: strings.ToUpper(req.Currency), Reason: req.Reason, CreatedBy: id.UserID, IdempotencyKey: key})
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	writeJSON(w, 201, map[string]any{"credit_note": c, "invoice": toInvoiceResponse(updated)})
}

func (h Handler) PlatformInvoicePDF(w http.ResponseWriter, r *http.Request) {
	if h.unavailable(w, r) {
		return
	}
	i, err := h.Service.GetInvoice(r.Context(), "", r.PathValue("invoice_id"))
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	writePDF(w, i)
}
func (h Handler) GetIssuerProfile(w http.ResponseWriter, r *http.Request) {
	if h.unavailable(w, r) {
		return
	}
	p, err := h.Service.Issuer(r.Context())
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	writeJSON(w, 200, p)
}
func (h Handler) UpdateIssuerProfile(w http.ResponseWriter, r *http.Request) {
	id, ok := transport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, 401, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if h.unavailable(w, r) {
		return
	}
	var p billingdomain.IssuerProfile
	if !decode(w, r, &p) {
		return
	}
	p.UpdatedBy = id.UserID
	v, err := h.Service.SetIssuer(r.Context(), p)
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	writeJSON(w, 200, v)
}
func (h Handler) ListPlatformPaymentInstructions(w http.ResponseWriter, r *http.Request) {
	if h.unavailable(w, r) {
		return
	}
	items, err := h.Service.Instructions(r.Context(), nil)
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}
func (h Handler) SavePlatformPaymentInstructions(w http.ResponseWriter, r *http.Request) {
	id, ok := transport.IdentityFromContext(r.Context())
	if !ok {
		writeError(w, r, 401, "UNAUTHORIZED", "Authentication required.")
		return
	}
	if h.unavailable(w, r) {
		return
	}
	var p billingdomain.PaymentInstructions
	if !decode(w, r, &p) {
		return
	}
	v, err := h.Service.SaveInstructions(r.Context(), p, id.UserID)
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	writeJSON(w, 201, v)
}
func (h Handler) Summary(w http.ResponseWriter, r *http.Request) {
	if h.unavailable(w, r) {
		return
	}
	from, err1 := time.Parse(time.RFC3339, r.URL.Query().Get("from"))
	to, err2 := time.Parse(time.RFC3339, r.URL.Query().Get("to"))
	if err1 != nil || err2 != nil {
		writeError(w, r, 400, "INVALID_DATE_RANGE", "from and to must be RFC3339 timestamps.")
		return
	}
	items, err := h.Service.Summary(r.Context(), from, to)
	if err != nil {
		writeBillingError(w, r, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items, "currency_policy": "Amounts remain separated by ISO 4217 currency; invoiced amounts are not received revenue."})
}

func (h Handler) unavailable(w http.ResponseWriter, r *http.Request) bool {
	if h.Service == nil {
		writeError(w, r, 503, "BILLING_UNAVAILABLE", "Billing service is unavailable.")
		return true
	}
	return false
}
func toInvoiceResponse(i billingdomain.Invoice) invoiceResponse {
	lines := make([]lineResponse, 0, len(i.Lines))
	for _, l := range i.Lines {
		lines = append(lines, lineResponse{Description: l.Description, Quantity: l.Quantity, UnitPrice: moneyResponse{l.UnitMinor, i.Currency}, LineTotal: moneyResponse{l.AmountMinor, i.Currency}})
	}
	m := func(v int64) moneyResponse { return moneyResponse{v, i.Currency} }
	return invoiceResponse{ID: i.ID, InvoiceNumber: i.InvoiceNumber, OrganizationID: i.OrganizationID, AgreementID: i.AgreementID, AgreementVersion: i.AgreementVersion, Type: i.Type, Currency: i.Currency, Subtotal: m(i.SubtotalMinor), Discount: m(i.DiscountMinor), Tax: m(i.TaxMinor), Total: m(i.TotalMinor), Paid: m(i.PaidMinor), Credited: m(i.CreditedMinor), BalanceDue: m(i.BalanceDueMinor), Status: i.Status, IssuedAt: i.IssuedAt, DueAt: i.DueAt, PeriodStart: i.ServicePeriodStart, PeriodEnd: i.ServicePeriodEnd, Lines: lines, Notes: i.Notes, CreatedAt: i.CreatedAt}
}
func submissionResponse(p billingdomain.PaymentSubmission) map[string]any {
	return map[string]any{"id": p.ID, "organization_id": p.OrganizationID, "invoice_id": p.InvoiceID, "reported_amount": moneyResponse{p.ReportedAmountMinor, p.ReportedCurrency}, "payment_method_name": p.PaymentMethodName, "transaction_reference": p.TransactionReference, "payment_date": p.PaymentDate, "notes": p.Notes, "status": p.Status, "submitted_by_user_id": p.SubmittedBy, "reviewed_by_user_id": p.ReviewedBy, "reviewed_at": p.ReviewedAt, "rejection_reason": p.RejectionReason, "created_at": p.CreatedAt}
}
func legacyBillingRecord(id, orgID string, agreementID *string, typ string, amount int64, currency, status, invoiceNumber string, dueAt, paidAt *time.Time, method, reference, notes, actor string, createdAt time.Time) map[string]any {
	return map[string]any{"id": id, "organization_id": orgID, "subscription_agreement_id": agreementID, "record_type": typ, "amount": moneyResponse{AmountMinor: amount, Currency: currency}, "status": status, "invoice_number": invoiceNumber, "due_at": dueAt, "paid_at": paidAt, "payment_method": method, "payment_reference": reference, "notes": notes, "recorded_by": actor, "created_at": createdAt}
}
func parseOptionalTime(s string) (*time.Time, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil, err
	}
	t = t.UTC()
	return &t, nil
}
func limit(r *http.Request) int { n, _ := strconv.Atoi(r.URL.Query().Get("limit")); return n }
func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(dst); err != nil {
		writeError(w, r, 400, "INVALID_JSON", "Request body must be valid JSON.")
		return false
	}
	return true
}
func writePDF(w http.ResponseWriter, i billingdomain.Invoice) {
	data, err := billingdocument.InvoicePDF(i)
	if err != nil {
		writeBillingError(w, nil, err)
		return
	}
	w.Header().Set("Content-Type", "application/pdf")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"%s.pdf\"", i.InvoiceNumber))
	w.Header().Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
func writeBillingError(w http.ResponseWriter, r *http.Request, err error) {
	status, code, msg := 500, "INTERNAL_ERROR", "An unexpected billing error occurred."
	switch {
	case errors.Is(err, billingdomain.ErrInvoiceNotFound):
		status, code, msg = 404, "INVOICE_NOT_FOUND", "Invoice was not found."
	case errors.Is(err, billingdomain.ErrPaymentNotFound):
		status, code, msg = 404, "PAYMENT_REPORT_NOT_FOUND", "Payment report was not found."
	case errors.Is(err, billingdomain.ErrInsufficientBalance):
		status, code, msg = 409, "INSUFFICIENT_BALANCE", "The operation exceeds the invoice balance."
	case errors.Is(err, billingdomain.ErrDuplicateRequest):
		status, code, msg = 409, "IDEMPOTENCY_CONFLICT", "The idempotency key was reused with different data."
	case errors.Is(err, billingdomain.ErrImmutableRecord):
		status, code, msg = 409, "FINANCIAL_RECORD_IMMUTABLE", "The financial record is already finalized."
	case errors.Is(err, billingdomain.ErrInvalidBilling), errors.Is(err, subdomain.ErrInvalidAgreement), errors.Is(err, subdomain.ErrInvalidCurrency), errors.Is(err, subdomain.ErrInvalidMoney):
		status, code, msg = 400, "INVALID_BILLING_RECORD", err.Error()
	}
	rid := ""
	if r != nil {
		rid = r.Header.Get("X-Request-ID")
	}
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": msg, "request_id": rid}})
}
func writeError(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	rid := ""
	if r != nil {
		rid = r.Header.Get("X-Request-ID")
	}
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": msg, "request_id": rid}})
}
func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
