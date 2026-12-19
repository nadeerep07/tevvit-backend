package domain

import "testing"

func TestPriceLines(t *testing.T) {
	old := Quotation{ServiceChargeMinor: 100, PartsChargeMinor: 50, SubtotalMinor: 150, TaxMinor: 10, TotalMinor: 160}
	if l := old.PriceLines(); len(l) != 2 || l[0].LineTotalMinor != 100 || l[1].Description != "Parts" {
		t.Fatalf("older quotation = %+v", l)
	}
	old.TotalMinor = 170
	if l := old.PriceLines(); l != nil {
		t.Fatalf("amounts that do not add up must be hidden: %+v", l)
	}
	if l := (Quotation{TotalMinor: 100}).PriceLines(); l != nil {
		t.Fatalf("no parts known = %+v", l)
	}
}
