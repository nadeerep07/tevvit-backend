package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

var e164Pattern = regexp.MustCompile(`^\+[1-9]\d{6,14}$`)

// DefaultPreferredLanguage is used when a customer record does not specify a language preference.
const DefaultPreferredLanguage = "en"

// Sentinel errors for the customers domain.
var (
	ErrCustomerNotFound     = errors.New("customer not found")
	ErrInvalidCustomer      = errors.New("invalid customer")
	ErrInvalidPhone         = errors.New("invalid E.164 phone number")
	ErrDuplicatePhone       = errors.New("customer phone number already exists in organization")
	ErrSubscriptionReadOnly = errors.New("organization subscription does not permit write operations")
)

// Customer represents a tenant-scoped customer profile.
type Customer struct {
	ID                string
	OrganizationID    string
	FullName          string
	PhoneE164         string
	Email             string
	WhatsAppConsent   bool
	PreferredLanguage string
	Notes             string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

// ValidatePhoneE164 enforces strict E.164 international phone number format (^\+[1-9]\d{6,14}$).
func ValidatePhoneE164(phone string) error {
	p := strings.TrimSpace(phone)
	if !e164Pattern.MatchString(p) {
		return fmt.Errorf("%w: %q must match E.164 format (e.g. +971501234567)", ErrInvalidPhone, phone)
	}
	return nil
}

// ValidateFullName validates a customer's display name.
func ValidateFullName(name string) error {
	trimmed := strings.TrimSpace(name)
	if len(trimmed) < 2 || len(trimmed) > 120 {
		return fmt.Errorf("%w: full_name must be between 2 and 120 characters", ErrInvalidCustomer)
	}
	return nil
}

// ValidateEmail validates an optional customer email address.
func ValidateEmail(email string) error {
	trimmed := strings.TrimSpace(email)
	if trimmed == "" {
		return nil
	}
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return fmt.Errorf("%w: email must not contain whitespace", ErrInvalidCustomer)
	}
	at := strings.IndexByte(trimmed, '@')
	if at <= 0 || at >= len(trimmed)-1 {
		return fmt.Errorf("%w: email must be a valid address", ErrInvalidCustomer)
	}
	domainPart := trimmed[at+1:]
	if !strings.Contains(domainPart, ".") || strings.HasPrefix(domainPart, ".") || strings.HasSuffix(domainPart, ".") {
		return fmt.Errorf("%w: email domain is invalid", ErrInvalidCustomer)
	}
	return nil
}

// Validate enforces all domain invariants on a Customer aggregate.
func (c Customer) Validate() error {
	if strings.TrimSpace(c.OrganizationID) == "" {
		return fmt.Errorf("%w: organization_id is required", ErrInvalidCustomer)
	}
	if err := ValidateFullName(c.FullName); err != nil {
		return err
	}
	if err := ValidatePhoneE164(c.PhoneE164); err != nil {
		return err
	}
	if err := ValidateEmail(c.Email); err != nil {
		return err
	}
	if len(strings.TrimSpace(c.Notes)) > 1000 {
		return fmt.Errorf("%w: notes must not exceed 1000 characters", ErrInvalidCustomer)
	}
	return nil
}
