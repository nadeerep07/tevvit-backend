package document

import (
	"bytes"
	"testing"

	billingdomain "github.com/tevvit/tevvit-backend/internal/modules/billing/domain"
)

func TestInvoicePDFUsesCurrencyAndMinorUnitFormatting(t *testing.T) {
	i := billingdomain.Invoice{OrganizationID: "org", InvoiceNumber: "TVT-INV-2026-00001", Type: billingdomain.InvoiceManual, Currency: "AED", SubtotalMinor: 1234, TotalMinor: 1234, BalanceDueMinor: 1234, Status: billingdomain.InvoiceIssued, IssuerSnapshot: billingdomain.IssuerSnapshot{TradingName: "Tevvit", TestMode: true}, Lines: []billingdomain.InvoiceLine{{Description: "Service", Quantity: 1, UnitMinor: 1234, AmountMinor: 1234}}}
	pdf, err := InvoicePDF(i)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-1.4")) {
		t.Fatal("missing PDF header")
	}
	for _, expected := range [][]byte{[]byte("AED 12.34"), []byte("TEST / DRAFT DOCUMENT"), []byte("TVT-INV-2026-00001")} {
		if !bytes.Contains(pdf, expected) {
			t.Errorf("PDF missing %q", expected)
		}
	}
}

func TestFormatMinorSupportsZeroAndThreeDecimalCurrencies(t *testing.T) {
	for currency, tc := range map[string]struct {
		amount int64
		want   string
	}{"JPY": {123, "123"}, "KWD": {1234, "1.234"}, "INR": {1234, "12.34"}} {
		if got := formatMinor(currency, tc.amount); got != tc.want {
			t.Errorf("%s: got %s, want %s", currency, got, tc.want)
		}
	}
}
