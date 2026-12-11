package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestValidatePhoneE164(t *testing.T) {
	valid := []string{
		"+971501234567",
		"+14155552671",
		"+442079460958",
		"+919876543210",
		"+1234567",
		"+123456789012345",
	}
	for _, phone := range valid {
		if err := ValidatePhoneE164(phone); err != nil {
			t.Errorf("ValidatePhoneE164(%q) unexpected error: %v", phone, err)
		}
	}

	invalid := []string{
		"",
		"971501234567",
		"+0501234567",
		"+123456",
		"+1234567890123456",
		"+971 50 123 4567",
		"+971-50-1234567",
		"+971abc12345",
	}
	for _, phone := range invalid {
		if err := ValidatePhoneE164(phone); !errors.Is(err, ErrInvalidPhone) {
			t.Errorf("ValidatePhoneE164(%q) = %v, want ErrInvalidPhone", phone, err)
		}
	}
}

func TestCustomerValidate(t *testing.T) {
	valid := Customer{
		OrganizationID: "org-1",
		FullName:       "Fatima Al Zahra",
		PhoneE164:      "+971501234567",
		Email:          "fatima@example.ae",
		Notes:          "Prefers WhatsApp updates",
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid customer failed validation: %v", err)
	}

	cases := []struct {
		name    string
		mutate  func(*Customer)
		wantErr error
	}{
		{"missing org", func(c *Customer) { c.OrganizationID = "" }, ErrInvalidCustomer},
		{"short name", func(c *Customer) { c.FullName = "A" }, ErrInvalidCustomer},
		{"long name", func(c *Customer) { c.FullName = strings.Repeat("a", 121) }, ErrInvalidCustomer},
		{"bad phone", func(c *Customer) { c.PhoneE164 = "0501234567" }, ErrInvalidPhone},
		{"bad email", func(c *Customer) { c.Email = "not-an-email" }, ErrInvalidCustomer},
		{"long notes", func(c *Customer) { c.Notes = strings.Repeat("x", 1001) }, ErrInvalidCustomer},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := valid
			tc.mutate(&c)
			if err := c.Validate(); !errors.Is(err, tc.wantErr) {
				t.Errorf("Validate() = %v, want %v", err, tc.wantErr)
			}
		})
	}
}
