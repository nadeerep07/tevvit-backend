package whatsapp

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

const (
	// ActionQuoteApprove is the structured payload prefix for quotation approval buttons.
	ActionQuoteApprove = "quote_approve"
	// ActionQuoteDecline is the structured payload prefix for quotation decline buttons.
	ActionQuoteDecline = "quote_decline"
)

// ButtonPayload represents a strictly structured, versioned quick-reply button payload:
//   - quote_approve:<org_id>:<quote_id>:v<version>
//   - quote_decline:<org_id>:<quote_id>:v<version>
type ButtonPayload struct {
	Action         string
	OrganizationID string
	QuotationID    string
	Version        int
}

// EncodeButtonPayload builds a validated versioned quick-reply button payload string.
func EncodeButtonPayload(action, orgID, quoteID string, version int) (string, error) {
	action = strings.TrimSpace(action)
	if action != ActionQuoteApprove && action != ActionQuoteDecline {
		return "", fmt.Errorf("invalid button action %q", action)
	}
	orgID = strings.TrimSpace(orgID)
	if orgID == "" || strings.Contains(orgID, ":") {
		return "", errors.New("organization_id must be non-empty and must not contain ':'")
	}
	quoteID = strings.TrimSpace(quoteID)
	if quoteID == "" || strings.Contains(quoteID, ":") {
		return "", errors.New("quotation_id must be non-empty and must not contain ':'")
	}
	if version < 1 {
		return "", fmt.Errorf("quotation version must be >= 1, got %d", version)
	}
	encoded := fmt.Sprintf("%s:%s:%s:v%d", action, orgID, quoteID, version)
	if len(encoded) > 256 {
		return "", fmt.Errorf("encoded button payload exceeds Meta 256-byte limit (%d bytes)", len(encoded))
	}
	return encoded, nil
}

// ParseButtonPayload parses and validates a structured quick-reply payload.
// Free-text strings or malformed payloads are always rejected.
func ParseButtonPayload(raw string) (ButtonPayload, error) {
	trimmed := strings.TrimSpace(raw)
	parts := strings.Split(trimmed, ":")
	if len(parts) != 4 {
		return ButtonPayload{}, fmt.Errorf("invalid button payload format")
	}

	action, orgID, quoteID, versionPart := parts[0], parts[1], parts[2], parts[3]
	if action != ActionQuoteApprove && action != ActionQuoteDecline {
		return ButtonPayload{}, fmt.Errorf("unsupported button action %q", action)
	}
	if orgID == "" || quoteID == "" {
		return ButtonPayload{}, errors.New("button payload missing organization_id or quotation_id")
	}
	if !strings.HasPrefix(versionPart, "v") || len(versionPart) < 2 {
		return ButtonPayload{}, fmt.Errorf("invalid version token %q", versionPart)
	}
	version, err := strconv.Atoi(versionPart[1:])
	if err != nil || version < 1 {
		return ButtonPayload{}, fmt.Errorf("invalid quotation version in %q", versionPart)
	}

	return ButtonPayload{
		Action:         action,
		OrganizationID: orgID,
		QuotationID:    quoteID,
		Version:        version,
	}, nil
}

// NormalizeE164Digits converts an E.164 phone number (e.g. "+971 50 123 4567")
// into Meta Cloud API digits-only format ("971501234567").
func NormalizeE164Digits(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", errors.New("phone number is required")
	}
	var b strings.Builder
	b.Grow(len(trimmed))
	for _, r := range trimmed {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '+' || r == '-' || r == '(' || r == ')' || unicode.IsSpace(r):
			continue
		default:
			return "", fmt.Errorf("phone number contains invalid character %q", r)
		}
	}
	digits := b.String()
	if len(digits) < 7 || len(digits) > 15 {
		return "", fmt.Errorf("phone number must have 7 to 15 E.164 digits, got %d", len(digits))
	}
	return digits, nil
}
