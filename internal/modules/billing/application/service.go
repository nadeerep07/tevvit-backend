package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	billingdomain "github.com/tevvit/tevvit-backend/internal/modules/billing/domain"
	subdomain "github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
)

type Repository interface {
	IssueInvoice(context.Context, billingdomain.Invoice) (billingdomain.Invoice, error)
	GetInvoice(context.Context, string, string) (billingdomain.Invoice, error)
	ListOrganizationInvoices(context.Context, string, int) ([]billingdomain.Invoice, error)
	RecordConfirmedPayment(context.Context, billingdomain.ConfirmedPayment) (billingdomain.ConfirmedPayment, billingdomain.Invoice, error)
	CreatePaymentSubmission(context.Context, billingdomain.PaymentSubmission) (billingdomain.PaymentSubmission, error)
	ListPaymentSubmissions(context.Context, string, int) ([]billingdomain.PaymentSubmission, error)
	VerifyPaymentSubmission(context.Context, string, billingdomain.ConfirmedPayment) (billingdomain.ConfirmedPayment, billingdomain.Invoice, error)
	RejectPaymentSubmission(context.Context, string, string, string, time.Time) (billingdomain.PaymentSubmission, error)
	CreateCreditNote(context.Context, billingdomain.CreditNote) (billingdomain.CreditNote, billingdomain.Invoice, error)
	GetIssuerProfile(context.Context) (billingdomain.IssuerProfile, error)
	UpdateIssuerProfile(context.Context, billingdomain.IssuerProfile) (billingdomain.IssuerProfile, error)
	ListPaymentInstructions(context.Context, *string) ([]billingdomain.PaymentInstructions, error)
	SavePaymentInstructions(context.Context, billingdomain.PaymentInstructions, string) (billingdomain.PaymentInstructions, error)
	Summarize(context.Context, time.Time, time.Time) ([]billingdomain.CurrencySummary, error)
	ListLegacyBillingRecords(context.Context, string, string, string, string, int) ([]billingdomain.LegacyBillingRecord, *string, bool, error)
	FindInvoiceByNumber(context.Context, string, string) (billingdomain.Invoice, error)
}

type Service struct {
	repo Repository
	now  func() time.Time
}

func NewService(repo Repository) (*Service, error) {
	if repo == nil {
		return nil, errors.New("billing repository is required")
	}
	return &Service{repo: repo, now: func() time.Time { return time.Now().UTC() }}, nil
}

func (s *Service) WithClock(now func() time.Time) *Service {
	if now != nil {
		s.now = now
	}
	return s
}

type IssueInvoiceInput struct {
	OrganizationID   string
	AgreementID      *string
	AgreementVersion *int
	Type             billingdomain.InvoiceType
	Currency         string
	Lines            []billingdomain.InvoiceLine
	DiscountMinor    int64
	TaxMinor         int64
	IssuedAt         time.Time
	DueAt            *time.Time
	PeriodStart      *time.Time
	PeriodEnd        *time.Time
	Notes            string
	IdempotencyKey   string
	ActorID          string
}

func (s *Service) IssueInvoice(ctx context.Context, in IssueInvoiceInput) (billingdomain.Invoice, error) {
	if strings.TrimSpace(in.OrganizationID) == "" || strings.TrimSpace(in.IdempotencyKey) == "" {
		return billingdomain.Invoice{}, billingdomain.ErrInvalidBilling
	}
	if in.IssuedAt.IsZero() {
		in.IssuedAt = s.now()
	}
	if in.DiscountMinor < 0 || in.TaxMinor < 0 {
		return billingdomain.Invoice{}, billingdomain.ErrInvalidBilling
	}
	var subtotal int64
	for idx := range in.Lines {
		line := &in.Lines[idx]
		if strings.TrimSpace(line.Description) == "" || line.Quantity <= 0 || line.UnitMinor < 0 {
			return billingdomain.Invoice{}, billingdomain.ErrInvalidBilling
		}
		if line.UnitMinor > 0 && line.Quantity > int64(^uint64(0)>>1)/line.UnitMinor {
			return billingdomain.Invoice{}, billingdomain.ErrInvalidBilling
		}
		line.AmountMinor = line.Quantity * line.UnitMinor
		if subtotal > int64(^uint64(0)>>1)-line.AmountMinor {
			return billingdomain.Invoice{}, billingdomain.ErrInvalidBilling
		}
		subtotal += line.AmountMinor
	}
	if in.DiscountMinor > subtotal || subtotal-in.DiscountMinor > int64(^uint64(0)>>1)-in.TaxMinor {
		return billingdomain.Invoice{}, billingdomain.ErrInvalidBilling
	}
	if subtotal-in.DiscountMinor+in.TaxMinor <= 0 {
		return billingdomain.Invoice{}, billingdomain.ErrInvalidBilling
	}
	profile, err := s.repo.GetIssuerProfile(ctx)
	if err != nil {
		return billingdomain.Invoice{}, err
	}
	issuer := billingdomain.IssuerSnapshot{
		TradingName: profile.TradingName, LegalProvider: profile.LegalProvider,
		BusinessAddress: profile.BusinessAddress, ContactEmail: profile.ContactEmail,
		ContactPhone: profile.ContactPhone, RegistrationID: profile.RegistrationID,
		TaxRegistration: profile.TaxRegistration, TaxTreatment: profile.TaxTreatment,
		TestMode: profile.TestMode,
	}
	i := billingdomain.Invoice{
		OrganizationID: strings.TrimSpace(in.OrganizationID), AgreementID: in.AgreementID,
		AgreementVersion: in.AgreementVersion, Type: in.Type, Currency: strings.ToUpper(strings.TrimSpace(in.Currency)),
		SubtotalMinor: subtotal, DiscountMinor: in.DiscountMinor, TaxMinor: in.TaxMinor,
		TotalMinor: subtotal - in.DiscountMinor + in.TaxMinor, BalanceDueMinor: subtotal - in.DiscountMinor + in.TaxMinor,
		Status: billingdomain.InvoiceIssued, IssuedAt: timePtr(in.IssuedAt), DueAt: in.DueAt,
		ServicePeriodStart: in.PeriodStart, ServicePeriodEnd: in.PeriodEnd, IssuerSnapshot: issuer,
		Notes: strings.TrimSpace(in.Notes), IdempotencyKey: in.IdempotencyKey, CreatedBy: in.ActorID,
		CreatedAt: s.now(), Lines: in.Lines,
	}
	if i.DueAt != nil && i.DueAt.Before(s.now()) {
		i.Status = billingdomain.InvoiceOverdue
	}
	if err := i.Validate(); err != nil {
		return billingdomain.Invoice{}, err
	}
	return s.repo.IssueInvoice(ctx, i)
}

func (s *Service) IssueSetupFee(ctx context.Context, ag subdomain.SubscriptionAgreement, dueAt *time.Time, key, actor string) (billingdomain.Invoice, error) {
	if ag.SetupFeeMinor <= 0 {
		return billingdomain.Invoice{}, fmt.Errorf("%w: agreement has no setup fee", billingdomain.ErrInvalidBilling)
	}
	version := ag.Version
	return s.IssueInvoice(ctx, IssueInvoiceInput{
		OrganizationID: ag.OrganizationID, AgreementID: &ag.ID, AgreementVersion: &version,
		Type: billingdomain.InvoiceSetupFee, Currency: ag.CurrencyCode,
		Lines: []billingdomain.InvoiceLine{{Description: "One-time onboarding fee", Quantity: 1, UnitMinor: ag.SetupFeeMinor}},
		DueAt: dueAt, IdempotencyKey: key, ActorID: actor,
	})
}

func (s *Service) IssueRecurring(ctx context.Context, ag subdomain.SubscriptionAgreement, start, end, dueAt time.Time, key, actor string) (billingdomain.Invoice, error) {
	if !end.After(start) {
		return billingdomain.Invoice{}, billingdomain.ErrInvalidBilling
	}
	version := ag.Version
	return s.IssueInvoice(ctx, IssueInvoiceInput{
		OrganizationID: ag.OrganizationID, AgreementID: &ag.ID, AgreementVersion: &version,
		Type: billingdomain.InvoiceRecurring, Currency: ag.CurrencyCode,
		Lines: []billingdomain.InvoiceLine{{Description: fmt.Sprintf("Subscription service %s to %s", start.UTC().Format("2006-01-02"), end.UTC().Format("2006-01-02")), Quantity: 1, UnitMinor: ag.RecurringPriceMinor}},
		DueAt: timePtr(dueAt), PeriodStart: timePtr(start), PeriodEnd: timePtr(end),
		IdempotencyKey: key, ActorID: actor,
	})
}

func (s *Service) RecordConfirmedPayment(ctx context.Context, p billingdomain.ConfirmedPayment) (billingdomain.ConfirmedPayment, billingdomain.Invoice, error) {
	if p.VerifiedAt.IsZero() {
		p.VerifiedAt = s.now()
	}
	if p.Provider == "" {
		p.Provider = "manual_external"
	}
	if p.SettlementCurrency == "" {
		p.SettlementCurrency = p.OriginalPaymentCurrency
	}
	if p.SettlementMinor == 0 {
		p.SettlementMinor = p.OriginalPaymentMinor
	}
	if err := p.Validate(); err != nil {
		return billingdomain.ConfirmedPayment{}, billingdomain.Invoice{}, err
	}
	return s.repo.RecordConfirmedPayment(ctx, p)
}

func (s *Service) ReportPayment(ctx context.Context, p billingdomain.PaymentSubmission) (billingdomain.PaymentSubmission, error) {
	if p.OrganizationID == "" || p.InvoiceID == "" || p.SubmittedBy == "" || p.IdempotencyKey == "" || p.ReportedAmountMinor <= 0 || strings.TrimSpace(p.TransactionReference) == "" {
		return billingdomain.PaymentSubmission{}, billingdomain.ErrInvalidBilling
	}
	if err := billingdomain.ValidateCurrency(p.ReportedCurrency); err != nil {
		return billingdomain.PaymentSubmission{}, err
	}
	if p.PaymentDate.IsZero() {
		p.PaymentDate = s.now()
	}
	p.Status, p.CreatedAt = billingdomain.SubmissionPending, s.now()
	return s.repo.CreatePaymentSubmission(ctx, p)
}

func (s *Service) ListPaymentSubmissions(ctx context.Context, status string, limit int) ([]billingdomain.PaymentSubmission, error) {
	return s.repo.ListPaymentSubmissions(ctx, status, limit)
}

func (s *Service) VerifySubmission(ctx context.Context, id string, p billingdomain.ConfirmedPayment) (billingdomain.ConfirmedPayment, billingdomain.Invoice, error) {
	if p.VerifiedAt.IsZero() {
		p.VerifiedAt = s.now()
	}
	if p.Provider == "" {
		p.Provider = "manual_external"
	}
	if p.SettlementCurrency == "" {
		p.SettlementCurrency = p.OriginalPaymentCurrency
	}
	if p.SettlementMinor == 0 {
		p.SettlementMinor = p.OriginalPaymentMinor
	}
	if strings.TrimSpace(p.IdempotencyKey) == "" || strings.TrimSpace(p.VerifiedBy) == "" || p.AllocatedInvoiceMinor <= 0 {
		return billingdomain.ConfirmedPayment{}, billingdomain.Invoice{}, billingdomain.ErrInvalidBilling
	}
	return s.repo.VerifyPaymentSubmission(ctx, id, p)
}

func (s *Service) RejectSubmission(ctx context.Context, id, actor, reason string) (billingdomain.PaymentSubmission, error) {
	if strings.TrimSpace(reason) == "" || strings.TrimSpace(actor) == "" {
		return billingdomain.PaymentSubmission{}, billingdomain.ErrInvalidBilling
	}
	return s.repo.RejectPaymentSubmission(ctx, id, actor, strings.TrimSpace(reason), s.now())
}

func (s *Service) CreditInvoice(ctx context.Context, c billingdomain.CreditNote) (billingdomain.CreditNote, billingdomain.Invoice, error) {
	if c.IdempotencyKey == "" || c.InvoiceID == "" || c.CreatedBy == "" || c.AmountMinor <= 0 || strings.TrimSpace(c.Reason) == "" {
		return billingdomain.CreditNote{}, billingdomain.Invoice{}, billingdomain.ErrInvalidBilling
	}
	if err := billingdomain.ValidateCurrency(c.Currency); err != nil {
		return billingdomain.CreditNote{}, billingdomain.Invoice{}, err
	}
	if c.CreatedAt.IsZero() {
		c.CreatedAt = s.now()
	}
	return s.repo.CreateCreditNote(ctx, c)
}

func (s *Service) GetInvoice(ctx context.Context, orgID, id string) (billingdomain.Invoice, error) {
	return s.repo.GetInvoice(ctx, orgID, id)
}
func (s *Service) ListInvoices(ctx context.Context, orgID string, limit int) ([]billingdomain.Invoice, error) {
	return s.repo.ListOrganizationInvoices(ctx, orgID, limit)
}
func (s *Service) ListLegacyBillingRecords(ctx context.Context, orgID, recordType, status, cursor string, limit int) ([]billingdomain.LegacyBillingRecord, *string, bool, error) {
	return s.repo.ListLegacyBillingRecords(ctx, orgID, recordType, status, cursor, limit)
}
func (s *Service) FindInvoiceByNumber(ctx context.Context, orgID, invoiceNumber string) (billingdomain.Invoice, error) {
	return s.repo.FindInvoiceByNumber(ctx, orgID, invoiceNumber)
}
func (s *Service) Summary(ctx context.Context, from, to time.Time) ([]billingdomain.CurrencySummary, error) {
	if from.IsZero() || to.IsZero() || !to.After(from) {
		return nil, billingdomain.ErrInvalidBilling
	}
	return s.repo.Summarize(ctx, from.UTC(), to.UTC())
}
func (s *Service) Issuer(ctx context.Context) (billingdomain.IssuerProfile, error) {
	return s.repo.GetIssuerProfile(ctx)
}
func (s *Service) SetIssuer(ctx context.Context, p billingdomain.IssuerProfile) (billingdomain.IssuerProfile, error) {
	if strings.TrimSpace(p.TradingName) == "" || strings.TrimSpace(p.UpdatedBy) == "" {
		return billingdomain.IssuerProfile{}, billingdomain.ErrInvalidBilling
	}
	if p.UpdatedAt.IsZero() {
		p.UpdatedAt = s.now()
	}
	return s.repo.UpdateIssuerProfile(ctx, p)
}
func (s *Service) Instructions(ctx context.Context, orgID *string) ([]billingdomain.PaymentInstructions, error) {
	return s.repo.ListPaymentInstructions(ctx, orgID)
}
func (s *Service) SaveInstructions(ctx context.Context, p billingdomain.PaymentInstructions, actor string) (billingdomain.PaymentInstructions, error) {
	if p.MethodName == "" || p.BeneficiaryName == "" || actor == "" || len(p.SupportedCurrencies) == 0 {
		return billingdomain.PaymentInstructions{}, billingdomain.ErrInvalidBilling
	}
	for _, currency := range p.SupportedCurrencies {
		if err := billingdomain.ValidateCurrency(currency); err != nil {
			return billingdomain.PaymentInstructions{}, err
		}
	}
	return s.repo.SavePaymentInstructions(ctx, p, actor)
}

func timePtr(t time.Time) *time.Time { x := t.UTC(); return &x }

func NewID(now time.Time) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[6:]); err != nil {
		return "", err
	}
	ms := uint64(now.UTC().UnixMilli())
	b[0], b[1], b[2], b[3], b[4], b[5] = byte(ms>>40), byte(ms>>32), byte(ms>>24), byte(ms>>16), byte(ms>>8), byte(ms)
	b[6] = (b[6] & 0x0f) | 0x70
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}
