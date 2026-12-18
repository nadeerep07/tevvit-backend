package application

import "testing"

func TestParsePhoneQuery(t *testing.T) {
	const stored = "+971501234567"
	cases := []struct {
		in      string
		isPhone bool
		matches bool
	}{
		{"4567", true, true},
		{"1234", true, false}, // in the middle, not the last four
		{"567", true, true},
		{"+971501234567", true, true},
		{"971501234567", true, true},
		{"0501234567", true, true},
		{"050 123 4567", true, true},
		{"050-123-4567", true, true},
		{"(050) 123 4567", true, true},
		{"00971 50 123 4567", true, true},
		{"0509999999", true, false},
		{"45", false, false},
		{"Ahmed", false, false},
		{"WO-4567", false, false},
		{"", false, false},
	}
	for _, c := range cases {
		p, ok := ParsePhoneQuery(c.in)
		if ok != c.isPhone {
			t.Errorf("ParsePhoneQuery(%q) ok = %v, want %v", c.in, ok, c.isPhone)
			continue
		}
		if ok && p.Matches(stored) != c.matches {
			t.Errorf("%q matches %s = %v, want %v", c.in, stored, !c.matches, c.matches)
		}
	}
}
