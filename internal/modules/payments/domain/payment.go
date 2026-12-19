package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// PaymentMethod identifies how a customer payment was collected by shop staff.
// Tevvit records manual payment entries and never claims online gateway processing.
type PaymentMethod string

const (
	PaymentMethodCash         PaymentMethod = "CASH"
	PaymentMethodCard         PaymentMethod = "CARD"
	PaymentMethodBankTransfer PaymentMethod = "BANK_TRANSFER"
	PaymentMethodPaymentLink  PaymentMethod = "PAYMENT_LINK"
	PaymentMethodOther        PaymentMethod = "OTHER"
)

// Valid reports whether the payment method is recognized.
func (m PaymentMethod) Valid() bool {
	switch m {
	case PaymentMethodCash,
		PaymentMethodCard,
		PaymentMethodBankTransfer,
		PaymentMethodPaymentLink,
		PaymentMethodOther:
		return true
	default:
		return false
	}
}

// PaymentStatus represents the computed payment settlement state of a work order.
type PaymentStatus string

const (
	PaymentStatusUnpaid        PaymentStatus = "UNPAID"
	PaymentStatusPartiallyPaid PaymentStatus = "PARTIALLY_PAID"
	PaymentStatusPaid          PaymentStatus = "PAID"
	PaymentStatusRefunded      PaymentStatus = "REFUNDED"
	PaymentStatusWaived        PaymentStatus = "WAIVED"
)

// Sentinel errors for the payments domain.
var (
	ErrInvalidPayment        = errors.New("invalid payment")
	ErrWorkOrderNotFound     = errors.New("work order not found")
	ErrMissingIdempotencyKey = errors.New("idempotency key is required for recording payments")
	ErrCurrencyMismatch      = errors.New("payment currency does not match work order currency")
	// ErrIdempotencyKeyReused means the key already belongs to a payment with other details.
	ErrIdempotencyKeyReused = errors.New("a different payment was already recorded with this key")
	ErrSubscriptionReadOnly = errors.New("organization subscription does not permit write operations")
)

// Payment represents an immutable, idempotent customer payment record in integer minor units.
type Payment struct {
	ID             string
	WorkOrderID    string
	OrganizationID string
	AmountMinor    int64
	CurrencyCode   string
	Method         PaymentMethod
	Reference      string
	Notes          string
	IdempotencyKey string
	RecordedBy     string
	RecordedByName string
	PaidAt         time.Time
	RecordedAt     time.Time
}

// Validate enforces financial and structural invariants on a Payment entity.
func (p Payment) Validate() error {
	if strings.TrimSpace(p.OrganizationID) == "" {
		return fmt.Errorf("%w: organization_id is required", ErrInvalidPayment)
	}
	if strings.TrimSpace(p.WorkOrderID) == "" {
		return fmt.Errorf("%w: work_order_id is required", ErrInvalidPayment)
	}
	if p.AmountMinor <= 0 {
		return fmt.Errorf("%w: amount_minor must be > 0", ErrInvalidPayment)
	}
	if len(strings.TrimSpace(p.CurrencyCode)) != 3 {
		return fmt.Errorf("%w: currency_code must be a 3-letter ISO 4217 code", ErrInvalidPayment)
	}
	if !p.Method.Valid() {
		return fmt.Errorf("%w: unsupported payment method %q", ErrInvalidPayment, p.Method)
	}
	if strings.TrimSpace(p.IdempotencyKey) == "" {
		return ErrMissingIdempotencyKey
	}
	return nil
}

// CalculatePaymentStatus derives the authoritative PaymentStatus from agreed and cumulative paid minor units.
func CalculatePaymentStatus(agreedMinor, totalPaidMinor int64) PaymentStatus {
	if totalPaidMinor <= 0 {
		return PaymentStatusUnpaid
	}
	if agreedMinor <= 0 || totalPaidMinor >= agreedMinor {
		return PaymentStatusPaid
	}
	return PaymentStatusPartiallyPaid
}
