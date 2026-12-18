package document

import (
	"bytes"
	"fmt"
	"strings"

	billingdomain "github.com/tevvit/tevvit-backend/internal/modules/billing/domain"
)

// InvoicePDF renders a self-contained one-page PDF using only immutable invoice
// and issuer snapshots. It does not query current settings or claim tax/legal
// registration details that were absent when the invoice was issued.
func InvoicePDF(invoice billingdomain.Invoice) ([]byte, error) {
	if err := invoice.Validate(); err != nil {
		return nil, err
	}
	lines := []string{
		invoice.IssuerSnapshot.TradingName,
		invoice.IssuerSnapshot.LegalProvider,
		invoice.IssuerSnapshot.BusinessAddress,
		invoice.IssuerSnapshot.ContactEmail,
		invoice.IssuerSnapshot.ContactPhone,
		"INVOICE " + invoice.InvoiceNumber,
		"Bill to organization ID: " + invoice.OrganizationID,
		"Status: " + string(invoice.Status),
		"Type: " + string(invoice.Type),
		"Currency: " + invoice.Currency,
		fmt.Sprintf("Subtotal: %s %s", invoice.Currency, formatMinor(invoice.Currency, invoice.SubtotalMinor)),
		fmt.Sprintf("Discount: %s %s", invoice.Currency, formatMinor(invoice.Currency, invoice.DiscountMinor)),
		fmt.Sprintf("Tax: %s %s", invoice.Currency, formatMinor(invoice.Currency, invoice.TaxMinor)),
		fmt.Sprintf("Total: %s %s", invoice.Currency, formatMinor(invoice.Currency, invoice.TotalMinor)),
		fmt.Sprintf("Confirmed payments: %s %s", invoice.Currency, formatMinor(invoice.Currency, invoice.PaidMinor)),
		fmt.Sprintf("Credits: %s %s", invoice.Currency, formatMinor(invoice.Currency, invoice.CreditedMinor)),
		fmt.Sprintf("Outstanding balance: %s %s", invoice.Currency, formatMinor(invoice.Currency, invoice.BalanceDueMinor)),
	}
	if invoice.IssuerSnapshot.TestMode {
		lines = append(lines, "TEST / DRAFT DOCUMENT")
	}
	if invoice.IssuedAt != nil {
		lines = append(lines, "Issued: "+invoice.IssuedAt.UTC().Format("2006-01-02"))
	}
	if invoice.DueAt != nil {
		lines = append(lines, "Due: "+invoice.DueAt.UTC().Format("2006-01-02"))
	}
	lines = append(lines, "Items:")
	for _, item := range invoice.Lines {
		lines = append(lines, fmt.Sprintf("%d x %s — %s %s", item.Quantity, item.Description, invoice.Currency, formatMinor(invoice.Currency, item.AmountMinor)))
	}
	if invoice.Notes != "" {
		lines = append(lines, "Notes: "+invoice.Notes)
	}
	content := makeContent(lines)
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 595 842] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content),
	}
	var out bytes.Buffer
	out.WriteString("%PDF-1.4\n% Tevvit invoice\n")
	offsets := make([]int, len(objects)+1)
	for i, object := range objects {
		offsets[i+1] = out.Len()
		fmt.Fprintf(&out, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := out.Len()
	fmt.Fprintf(&out, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, offset := range offsets[1:] {
		fmt.Fprintf(&out, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&out, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return out.Bytes(), nil
}

func formatMinor(currency string, amount int64) string {
	exponent := 2
	switch strings.ToUpper(currency) {
	case "JPY", "KRW", "CLP", "VND", "XAF", "XOF", "XPF":
		exponent = 0
	case "BHD", "IQD", "JOD", "KWD", "LYD", "OMR", "TND":
		exponent = 3
	}
	if exponent == 0 {
		return fmt.Sprintf("%d", amount)
	}
	divisor := int64(100)
	if exponent == 3 {
		divisor = 1000
	}
	return fmt.Sprintf("%d.%0*d", amount/divisor, exponent, amount%divisor)
}

func makeContent(lines []string) string {
	var b strings.Builder
	b.WriteString("BT\n/F1 11 Tf\n48 794 Td\n14 TL\n")
	for i, line := range lines {
		if i > 0 {
			b.WriteString("T*\n")
		}
		fmt.Fprintf(&b, "(%s) Tj\n", pdfEscape(line))
	}
	b.WriteString("ET\n")
	return b.String()
}

func pdfEscape(value string) string {
	var b strings.Builder
	for _, r := range value {
		if r < 32 || r > 126 {
			b.WriteByte('?')
			continue
		}
		if r == '(' || r == ')' || r == '\\' {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
