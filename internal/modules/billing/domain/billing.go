package domain

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"
)

type InvoiceType string

const (
	InvoiceRecurring InvoiceType = "RECURRING"
	InvoiceSetupFee  InvoiceType = "SETUP_FEE"
	InvoiceManual    InvoiceType = "MANUAL"
)

type InvoiceStatus string

const (
	InvoiceDraft         InvoiceStatus = "DRAFT"
	InvoiceIssued        InvoiceStatus = "ISSUED"
	InvoicePartiallyPaid InvoiceStatus = "PARTIALLY_PAID"
	InvoicePaid          InvoiceStatus = "PAID"
	InvoiceCredited      InvoiceStatus = "CREDITED"
	InvoiceOverdue       InvoiceStatus = "OVERDUE"
	InvoiceVoid          InvoiceStatus = "VOID"
)

type SubmissionStatus string

const (
	SubmissionPending   SubmissionStatus = "PENDING_VERIFICATION"
	SubmissionVerified  SubmissionStatus = "VERIFIED"
	SubmissionRejected  SubmissionStatus = "REJECTED"
	SubmissionCancelled SubmissionStatus = "CANCELLED"
)

var (
	ErrInvalidBilling      = errors.New("invalid billing record")
	ErrInvoiceNotFound     = errors.New("invoice not found")
	ErrPaymentNotFound     = errors.New("payment submission not found")
	ErrDuplicateRequest    = errors.New("idempotency key already used")
	ErrInsufficientBalance = errors.New("payment allocation exceeds invoice balance")
	ErrImmutableRecord     = errors.New("financial records are immutable")
)

var fxRatePattern = regexp.MustCompile(`^[0-9]+(?:\.[0-9]+)?$`)

type InvoiceLine struct {
	Description string
	Quantity    int64
	UnitMinor   int64
	AmountMinor int64
}

type Invoice struct {
	ID                 string
	InvoiceNumber      string
	OrganizationID     string
	AgreementID        *string
	AgreementVersion   *int
	Type               InvoiceType
	Currency           string
	SubtotalMinor      int64
	DiscountMinor      int64
	TaxMinor           int64
	TotalMinor         int64
	PaidMinor          int64
	CreditedMinor      int64
	BalanceDueMinor    int64
	Status             InvoiceStatus
	IssuedAt           *time.Time
	DueAt              *time.Time
	ServicePeriodStart *time.Time
	ServicePeriodEnd   *time.Time
	IssuerSnapshot     IssuerSnapshot
	Notes              string
	IdempotencyKey     string
	CreatedBy          string
	CreatedAt          time.Time
	Lines              []InvoiceLine
}

type IssuerSnapshot struct {
	TradingName     string
	LegalProvider   string
	BusinessAddress string
	ContactEmail    string
	ContactPhone    string
	RegistrationID  string
	TaxRegistration string
	TaxTreatment    string
	TestMode        bool
}

type PaymentSubmission struct {
	ID                   string           `json:"id"`
	OrganizationID       string           `json:"organization_id"`
	InvoiceID            string           `json:"invoice_id"`
	ReportedAmountMinor  int64            `json:"reported_amount_minor"`
	ReportedCurrency     string           `json:"reported_currency"`
	PaymentMethodName    string           `json:"payment_method_name"`
	TransactionReference string           `json:"transaction_reference"`
	PaymentDate          time.Time        `json:"payment_date"`
	Notes                string           `json:"notes"`
	Status               SubmissionStatus `json:"status"`
	SubmittedBy          string           `json:"submitted_by_user_id"`
	ReviewedBy           string           `json:"reviewed_by_user_id,omitempty"`
	ReviewedAt           *time.Time       `json:"reviewed_at,omitempty"`
	RejectionReason      string           `json:"rejection_reason,omitempty"`
	IdempotencyKey       string           `json:"-"`
	CreatedAt            time.Time        `json:"created_at"`
}

type ConfirmedPayment struct {
	ID                      string    `json:"id"`
	OrganizationID          string    `json:"organization_id"`
	InvoiceID               string    `json:"invoice_id"`
	SubmissionID            *string   `json:"submission_id,omitempty"`
	InvoiceCurrency         string    `json:"invoice_currency"`
	AllocatedInvoiceMinor   int64     `json:"allocated_invoice_amount_minor"`
	OriginalPaymentCurrency string    `json:"original_payment_currency"`
	OriginalPaymentMinor    int64     `json:"original_payment_amount_minor"`
	SettlementCurrency      string    `json:"settlement_currency"`
	SettlementMinor         int64     `json:"settlement_amount_minor"`
	ExchangeRateDisplay     string    `json:"exchange_rate_display,omitempty"`
	BankFeeMinor            int64     `json:"bank_fee_minor"`
	ExchangeDifferenceMinor int64     `json:"exchange_difference_minor"`
	Provider                string    `json:"provider"`
	PaymentMethodName       string    `json:"payment_method_name"`
	TransactionReference    string    `json:"transaction_reference"`
	ReceiptNumber           string    `json:"receipt_number"`
	VerifiedBy              string    `json:"verified_by_user_id"`
	VerifiedAt              time.Time `json:"verified_at"`
	IdempotencyKey          string    `json:"-"`
}

type CreditNote struct {
	ID               string    `json:"id"`
	CreditNoteNumber string    `json:"credit_note_number"`
	InvoiceID        string    `json:"invoice_id"`
	OrganizationID   string    `json:"organization_id"`
	AmountMinor      int64     `json:"amount_minor"`
	Currency         string    `json:"currency"`
	Reason           string    `json:"reason"`
	CreatedBy        string    `json:"created_by_user_id"`
	CreatedAt        time.Time `json:"created_at"`
	IdempotencyKey   string    `json:"-"`
}

type PaymentInstructions struct {
	ID                    string   `json:"id"`
	OrganizationID        *string  `json:"organization_id,omitempty"`
	MethodName            string   `json:"method_name"`
	BeneficiaryName       string   `json:"beneficiary_name"`
	BankName              string   `json:"bank_name"`
	AccountDetails        string   `json:"account_details"`
	SWIFTBIC              string   `json:"swift_bic"`
	SupportedCurrencies   []string `json:"supported_currencies"`
	ReferenceInstructions string   `json:"reference_instructions"`
	AdditionalGuidance    string   `json:"additional_guidance"`
	Active                bool     `json:"is_active"`
}

type IssuerProfile struct {
	ID              string    `json:"id,omitempty"`
	TradingName     string    `json:"trading_name"`
	LegalProvider   string    `json:"legal_provider_name,omitempty"`
	BusinessAddress string    `json:"business_address,omitempty"`
	ContactEmail    string    `json:"contact_email,omitempty"`
	ContactPhone    string    `json:"contact_phone,omitempty"`
	RegistrationID  string    `json:"registration_id,omitempty"`
	TaxRegistration string    `json:"tax_registration_id,omitempty"`
	TaxTreatment    string    `json:"tax_treatment"`
	TestMode        bool      `json:"is_test_mode"`
	Active          bool      `json:"is_active"`
	UpdatedAt       time.Time `json:"updated_at,omitempty"`
	UpdatedBy       string    `json:"updated_by,omitempty"`
}

// CurrencySummary keeps each measure in its source currency. Invoiced,
// outstanding and credited use invoice currencies; collected uses actual
// settlement currencies from confirmed external payment records.
type CurrencySummary struct {
	Currency         string `json:"currency"`
	InvoicedMinor    int64  `json:"invoiced_minor"`
	CollectedMinor   int64  `json:"collected_minor"`
	OutstandingMinor int64  `json:"outstanding_minor"`
	CreditedMinor    int64  `json:"credited_minor"`
}

// LegacyBillingRecord preserves the original OpenAPI BillingRecord view while
// sourcing every row from the authoritative invoice/payment/credit ledgers.
type LegacyBillingRecord struct {
	ID               string     `json:"id"`
	OrganizationID   string     `json:"organization_id"`
	AgreementID      *string    `json:"subscription_agreement_id,omitempty"`
	Type             string     `json:"record_type"`
	AmountMinor      int64      `json:"amount_minor"`
	Currency         string     `json:"currency"`
	Status           string     `json:"status"`
	InvoiceNumber    string     `json:"invoice_number,omitempty"`
	DueAt            *time.Time `json:"due_at,omitempty"`
	PaidAt           *time.Time `json:"paid_at,omitempty"`
	PaymentMethod    string     `json:"payment_method,omitempty"`
	PaymentReference string     `json:"payment_reference,omitempty"`
	Notes            string     `json:"notes,omitempty"`
	RecordedBy       string     `json:"recorded_by,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
}

func (i Invoice) Validate() error {
	if strings.TrimSpace(i.OrganizationID) == "" {
		return fmt.Errorf("%w: organization is required", ErrInvalidBilling)
	}
	if !validInvoiceType(i.Type) || !validInvoiceStatus(i.Status) {
		return fmt.Errorf("%w: invalid invoice type or status", ErrInvalidBilling)
	}
	if i.Type == InvoiceRecurring && (i.AgreementID == nil || i.AgreementVersion == nil || i.ServicePeriodStart == nil || i.ServicePeriodEnd == nil) {
		return fmt.Errorf("%w: recurring invoice requires agreement version and service period", ErrInvalidBilling)
	}
	if i.Type == InvoiceSetupFee && (i.AgreementID == nil || i.AgreementVersion == nil) {
		return fmt.Errorf("%w: setup fee invoice requires a versioned subscription agreement", ErrInvalidBilling)
	}
	if err := ValidateCurrency(i.Currency); err != nil {
		return err
	}
	if i.SubtotalMinor < 0 || i.DiscountMinor < 0 || i.TaxMinor < 0 || i.TotalMinor < 0 || i.PaidMinor < 0 || i.CreditedMinor < 0 || i.BalanceDueMinor < 0 {
		return fmt.Errorf("%w: invoice amounts cannot be negative", ErrInvalidBilling)
	}
	if i.DiscountMinor > i.SubtotalMinor {
		return fmt.Errorf("%w: discount exceeds subtotal", ErrInvalidBilling)
	}
	if i.SubtotalMinor-i.DiscountMinor > int64(^uint64(0)>>1)-i.TaxMinor {
		return fmt.Errorf("%w: invoice total overflow", ErrInvalidBilling)
	}
	if i.TotalMinor != i.SubtotalMinor-i.DiscountMinor+i.TaxMinor {
		return fmt.Errorf("%w: invoice total does not match line totals, discount and tax", ErrInvalidBilling)
	}
	if i.PaidMinor > i.TotalMinor || i.CreditedMinor > i.TotalMinor-i.PaidMinor || i.BalanceDueMinor != i.TotalMinor-i.PaidMinor-i.CreditedMinor {
		return fmt.Errorf("%w: invoice balance is inconsistent", ErrInvalidBilling)
	}
	for _, line := range i.Lines {
		if strings.TrimSpace(line.Description) == "" || line.Quantity <= 0 || line.UnitMinor < 0 || line.AmountMinor < 0 {
			return fmt.Errorf("%w: invalid invoice line", ErrInvalidBilling)
		}
		if line.Quantity > 0 && line.UnitMinor > 0 && line.Quantity > int64(^uint64(0)>>1)/line.UnitMinor {
			return fmt.Errorf("%w: invoice line amount overflow", ErrInvalidBilling)
		}
		if line.Quantity*line.UnitMinor != line.AmountMinor {
			return fmt.Errorf("%w: invoice line amount mismatch", ErrInvalidBilling)
		}
	}
	return nil
}

func (p ConfirmedPayment) Validate() error {
	if p.AllocatedInvoiceMinor <= 0 || p.OriginalPaymentMinor <= 0 || p.SettlementMinor <= 0 || p.BankFeeMinor < 0 {
		return fmt.Errorf("%w: payment amounts must be positive and fees non-negative", ErrInvalidBilling)
	}
	for _, code := range []string{p.InvoiceCurrency, p.OriginalPaymentCurrency, p.SettlementCurrency} {
		if err := ValidateCurrency(code); err != nil {
			return err
		}
	}
	if p.InvoiceCurrency != p.OriginalPaymentCurrency || p.InvoiceCurrency != p.SettlementCurrency || p.OriginalPaymentCurrency != p.SettlementCurrency {
		rate := strings.TrimSpace(p.ExchangeRateDisplay)
		rational, ok := new(big.Rat).SetString(rate)
		if !fxRatePattern.MatchString(rate) || !ok || rational.Sign() <= 0 {
			return fmt.Errorf("%w: cross-currency allocation requires a positive decimal exchange rate", ErrInvalidBilling)
		}
	}
	if strings.TrimSpace(p.TransactionReference) == "" || strings.TrimSpace(p.IdempotencyKey) == "" {
		return fmt.Errorf("%w: transaction reference and idempotency key are required", ErrInvalidBilling)
	}
	return nil
}

func ValidateCurrency(code string) error {
	if len(code) != 3 {
		return fmt.Errorf("%w: currency must be a three-letter ISO code", ErrInvalidBilling)
	}
	for _, c := range code {
		if c < 'A' || c > 'Z' {
			return fmt.Errorf("%w: currency must be uppercase ISO 4217", ErrInvalidBilling)
		}
	}
	return nil
}

func validInvoiceType(t InvoiceType) bool {
	return t == InvoiceRecurring || t == InvoiceSetupFee || t == InvoiceManual
}
func validInvoiceStatus(s InvoiceStatus) bool {
	return s == InvoiceDraft || s == InvoiceIssued || s == InvoicePartiallyPaid || s == InvoicePaid || s == InvoiceCredited || s == InvoiceOverdue || s == InvoiceVoid
}
