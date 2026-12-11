package domain

import (
	"errors"
	"testing"
)

func TestCalculatePaymentStatus(t *testing.T) {
	tests := []struct {
		name      string
		agreed    int64
		totalPaid int64
		want      PaymentStatus
	}{
		{"unpaid zero", 50000, 0, PaymentStatusUnpaid},
		{"unpaid negative guard", 50000, -100, PaymentStatusUnpaid},
		{"partially paid", 50000, 20000, PaymentStatusPartiallyPaid},
		{"exact full paid", 50000, 50000, PaymentStatusPaid},
		{"overpaid still paid", 50000, 55000, PaymentStatusPaid},
		{"zero agreed with positive payment", 0, 10000, PaymentStatusPaid},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := CalculatePaymentStatus(tc.agreed, tc.totalPaid); got != tc.want {
				t.Fatalf("CalculatePaymentStatus(%d, %d) = %q, want %q", tc.agreed, tc.totalPaid, got, tc.want)
			}
		})
	}
}

func TestPaymentValidate(t *testing.T) {
	valid := Payment{
		ID:             "pay-1",
		WorkOrderID:    "wo-1",
		OrganizationID: "org-1",
		AmountMinor:    25000,
		CurrencyCode:   "AED",
		Method:         PaymentMethodCash,
		IdempotencyKey: "idem-1",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid.Validate() unexpected error: %v", err)
	}

	zeroAmt := valid
	zeroAmt.AmountMinor = 0
	if !errors.Is(zeroAmt.Validate(), ErrInvalidPayment) {
		t.Fatalf("expected ErrInvalidPayment for zero amount")
	}

	noIdem := valid
	noIdem.IdempotencyKey = ""
	if !errors.Is(noIdem.Validate(), ErrMissingIdempotencyKey) {
		t.Fatalf("expected ErrMissingIdempotencyKey for empty idempotency key")
	}

	badMethod := valid
	badMethod.Method = "CRYPTO"
	if !errors.Is(badMethod.Validate(), ErrInvalidPayment) {
		t.Fatalf("expected ErrInvalidPayment for unsupported method")
	}
}
