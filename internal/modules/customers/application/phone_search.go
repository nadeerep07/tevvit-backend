package application

import "strings"

// PhoneQuery describes how a search box entry should be matched against stored E.164 numbers.
//
// Shop staff type numbers the way customers say them: "050 123 4567", "+971-50-1234567",
// "00971501234567" or just the last four digits "4567". Stored numbers are E.164
// ("+971501234567"), so a plain text match misses most of these.
type PhoneQuery struct {
	// Digits are the digits to look for, with formatting and any leading zeros removed.
	Digits string
	// LastDigits is true for a short entry (3–4 digits): it must match the end of the number.
	LastDigits bool
}

// ParsePhoneQuery reports whether q looks like a phone number (or the end of one) and, if so,
// how to match it. Entries that contain letters or fewer than 3 digits are not phone queries.
func ParsePhoneQuery(q string) (PhoneQuery, bool) {
	q = strings.TrimSpace(q)
	if q == "" {
		return PhoneQuery{}, false
	}
	var b strings.Builder
	for i, r := range q {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '(' || r == ')' || r == '.':
		case r == '+' && i == 0:
		default:
			return PhoneQuery{}, false
		}
	}
	digits := b.String()
	if len(digits) < 3 {
		return PhoneQuery{}, false
	}
	if len(digits) <= 4 {
		return PhoneQuery{Digits: digits, LastDigits: true}, true
	}
	// "0501234567" (local trunk 0) and "00971…" (international prefix) both drop their leading
	// zeros so they line up with the digits of "+971501234567".
	trimmed := strings.TrimLeft(digits, "0")
	if len(trimmed) < 3 {
		return PhoneQuery{}, false
	}
	return PhoneQuery{Digits: trimmed}, true
}

// LikePattern is the SQL LIKE pattern to compare against the digits-only form of a stored number.
func (p PhoneQuery) LikePattern() string {
	if p.LastDigits {
		return "%" + p.Digits
	}
	return "%" + p.Digits + "%"
}

// Matches reports whether the stored E.164 number matches this query.
func (p PhoneQuery) Matches(phoneE164 string) bool {
	var b strings.Builder
	for _, r := range phoneE164 {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	stored := b.String()
	if p.LastDigits {
		return strings.HasSuffix(stored, p.Digits)
	}
	return strings.Contains(stored, p.Digits)
}
