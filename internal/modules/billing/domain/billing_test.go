package domain

import (
	"errors"
	"testing"
	"time"
)

func TestInvoiceValidateAndBalance(t *testing.T) {
	i := Invoice{
		OrganizationID: "org-1", InvoiceNumber: "TVT-INV-2026-00001", Type: InvoiceSetupFee,
		AgreementID: ptrBillingTest("agreement-1"), AgreementVersion: intPtrBillingTest(1),
		Currency: "AED", SubtotalMinor: 10000, DiscountMinor: 1000, TaxMinor: 0,
		TotalMinor: 9000, PaidMinor: 2000, CreditedMinor: 1000, BalanceDueMinor: 6000,
		Status: InvoicePartiallyPaid, CreatedAt: time.Now().UTC(),
		Lines: []InvoiceLine{{Description: "One-time onboarding", Quantity: 1, UnitMinor: 10000, AmountMinor: 10000}},
	}
	if err := i.Validate(); err != nil {
		t.Fatalf("valid invoice rejected: %v", err)
	}
	i.BalanceDueMinor++
	if err := i.Validate(); err == nil {
		t.Fatal("inconsistent balance accepted")
	}
}

func ptrBillingTest(v string) *string { return &v }
func intPtrBillingTest(v int) *int    { return &v }

func TestInvoiceRejectsUnsupportedMoneyAndNegativeAmounts(t *testing.T) {
	base := Invoice{OrganizationID: "org-1", InvoiceNumber: "TVT-INV-2026-00001", Type: InvoiceManual, Currency: "AED", SubtotalMinor: 100, TotalMinor: 100, BalanceDueMinor: 100, Status: InvoiceIssued}
	if err := base.Validate(); err != nil {
		t.Fatalf("valid invoice rejected: %v", err)
	}
	base.Currency = "AED$"
	if err := base.Validate(); err == nil {
		t.Fatal("invalid currency accepted")
	}
	base.Currency, base.PaidMinor = "AED", -1
	if err := base.Validate(); err == nil {
		t.Fatal("negative payment accepted")
	}
}

func TestConfirmedPaymentRequiresExplicitFXForDifferentCurrencies(t *testing.T) {
	p := ConfirmedPayment{InvoiceCurrency: "AED", AllocatedInvoiceMinor: 100, OriginalPaymentCurrency: "INR", OriginalPaymentMinor: 2000, SettlementCurrency: "INR", SettlementMinor: 2000, TransactionReference: "bank-1", IdempotencyKey: "key-1"}
	if err := p.Validate(); err == nil {
		t.Fatal("cross-currency payment without rate accepted")
	}
	p.ExchangeRateDisplay = "20.000000"
	if err := p.Validate(); err != nil {
		t.Fatalf("explicit cross-currency payment rejected: %v", err)
	}
}

func TestConfirmedPaymentRequiresPositiveDecimalFX(t *testing.T) {
	for _, rate := range []string{"", "0", "-1", "abc", "1e3", "1.25"} {
		p := ConfirmedPayment{InvoiceCurrency: "AED", AllocatedInvoiceMinor: 100, OriginalPaymentCurrency: "INR", OriginalPaymentMinor: 2000, SettlementCurrency: "INR", SettlementMinor: 2000, ExchangeRateDisplay: rate, TransactionReference: "bank-1", IdempotencyKey: "key-1"}
		err := p.Validate()
		if rate == "1.25" && err != nil {
			t.Errorf("positive decimal rate rejected: %v", err)
		}
		if rate != "1.25" && err == nil {
			t.Errorf("invalid rate %q accepted", rate)
		}
	}
}

func TestInvoiceValidationErrorsAreTyped(t *testing.T) {
	i := Invoice{OrganizationID: "org-1", InvoiceNumber: "TVT-INV-2026-1", Type: InvoiceManual, Currency: "AED", Status: InvoiceIssued, SubtotalMinor: 1, TotalMinor: 2, BalanceDueMinor: 2}
	if err := i.Validate(); !errors.Is(err, ErrInvalidBilling) {
		t.Fatalf("error = %v, want ErrInvalidBilling", err)
	}
}
