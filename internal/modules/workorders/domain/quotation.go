package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// QuotationStatus represents the lifecycle state of a versioned quotation.
type QuotationStatus string

const (
	QuotationStatusDraft      QuotationStatus = "DRAFT"
	QuotationStatusSent       QuotationStatus = "SENT"
	QuotationStatusApproved   QuotationStatus = "APPROVED"
	QuotationStatusRejected   QuotationStatus = "REJECTED"
	QuotationStatusSuperseded QuotationStatus = "SUPERSEDED"
	QuotationStatusExpired    QuotationStatus = "EXPIRED"
	QuotationStatusCancelled  QuotationStatus = "CANCELLED"
)

// Valid reports whether the quotation status is recognized.
func (s QuotationStatus) Valid() bool {
	switch s {
	case QuotationStatusDraft,
		QuotationStatusSent,
		QuotationStatusApproved,
		QuotationStatusRejected,
		QuotationStatusSuperseded,
		QuotationStatusExpired,
		QuotationStatusCancelled:
		return true
	default:
		return false
	}
}

// QuotationDecision represents a customer's approve/reject outcome for a quotation.
type QuotationDecision string

const (
	QuotationDecisionApproved QuotationDecision = "APPROVED"
	QuotationDecisionRejected QuotationDecision = "REJECTED"
)

// ParseQuotationDecision normalizes APPROVE/APPROVED and REJECT/REJECTED/DECLINE into canonical values.
func ParseQuotationDecision(raw string) (QuotationDecision, error) {
	switch strings.ToUpper(strings.TrimSpace(raw)) {
	case "APPROVE", "APPROVED":
		return QuotationDecisionApproved, nil
	case "REJECT", "REJECTED", "DECLINE", "DECLINED":
		return QuotationDecisionRejected, nil
	default:
		return "", fmt.Errorf("%w: unsupported decision %q", ErrInvalidQuotation, raw)
	}
}

// DecisionSource records the provenance of a customer quotation decision.
type DecisionSource string

const (
	DecisionSourceManualStaff        DecisionSource = "MANUAL_STAFF"
	DecisionSourceManualInPerson     DecisionSource = "MANUAL_IN_PERSON"
	DecisionSourceManualPhone        DecisionSource = "MANUAL_PHONE"
	DecisionSourceManualWhatsApp     DecisionSource = "MANUAL_WHATSAPP"
	DecisionSourceWhatsAppButton     DecisionSource = "WHATSAPP_BUTTON"
	DecisionSourceWhatsAppQuickReply DecisionSource = "WHATSAPP_QUICK_REPLY"
	DecisionSourceCustomerPortal     DecisionSource = "CUSTOMER_PORTAL"
)

// Valid reports whether the decision source is recognized.
func (s DecisionSource) Valid() bool {
	switch s {
	case DecisionSourceManualStaff,
		DecisionSourceManualInPerson,
		DecisionSourceManualPhone,
		DecisionSourceManualWhatsApp,
		DecisionSourceWhatsAppButton,
		DecisionSourceWhatsAppQuickReply,
		DecisionSourceCustomerPortal:
		return true
	default:
		return false
	}
}

// Sentinel errors for versioned quotations.
var (
	ErrQuotationNotFound     = errors.New("quotation not found")
	ErrInvalidQuotation      = errors.New("invalid quotation")
	ErrQuotationNotDecidable = errors.New("quotation is no longer open for decision")
)

// QuotationLineItem represents a single itemized charge in integer minor units.
type QuotationLineItem struct {
	ID             string
	Description    string
	Quantity       int
	UnitPriceMinor int64
	LineTotalMinor int64
	CurrencyCode   string
}

// Quotation represents an immutable versioned estimate for a work order.
// All monetary values are stored strictly in integer minor units alongside an ISO 4217 currency code.
type Quotation struct {
	ID                 string
	WorkOrderID        string
	OrganizationID     string
	Version            int
	Status             QuotationStatus
	ServiceChargeMinor int64
	PartsChargeMinor   int64
	SubtotalMinor      int64
	DiscountMinor      int64
	TaxMinor           int64
	TotalMinor         int64
	CurrencyCode       string
	LineItems          []QuotationLineItem
	Diagnosis          string
	Notes              string
	ExpiresAt          *time.Time
	DecisionSource     DecisionSource
	DecidedBy          string
	DecidedAt          *time.Time
	DecisionReason     string
	DecisionNotes      string
	CreatedBy          string
	CreatedAt          time.Time
}

// CanDecide reports whether the quotation is currently open to accept an approval or rejection at now.
func (q Quotation) CanDecide(now time.Time) bool {
	if q.Status != QuotationStatusSent {
		return false
	}
	if q.ExpiresAt != nil && now.After(*q.ExpiresAt) {
		return false
	}
	return true
}

// SameOffer reports whether two quotations are the same to the customer: same lines, discount, tax,
// total and note. Agreeing to one then means agreeing to the other.
func (q Quotation) SameOffer(o Quotation) bool {
	if q.TotalMinor != o.TotalMinor || q.CurrencyCode != o.CurrencyCode || q.DiscountMinor != o.DiscountMinor ||
		q.TaxMinor != o.TaxMinor || q.ServiceChargeMinor != o.ServiceChargeMinor || q.PartsChargeMinor != o.PartsChargeMinor ||
		q.Notes != o.Notes || q.Diagnosis != o.Diagnosis || len(q.LineItems) != len(o.LineItems) {
		return false
	}
	for i, l := range q.LineItems {
		m := o.LineItems[i]
		if l.Description != m.Description || l.Quantity != m.Quantity || l.UnitPriceMinor != m.UnitPriceMinor {
			return false
		}
	}
	return true
}

// PriceLines returns the lines shown to the customer next to the total. Older quotations without
// stored lines use their service and parts charges. It returns nil when the parts would not add up
// to the total, so a customer never sees amounts that contradict the price.
func (q Quotation) PriceLines() []QuotationLineItem {
	lines := q.LineItems
	if len(lines) == 0 {
		for _, c := range []QuotationLineItem{
			{Description: "Service", Quantity: 1, LineTotalMinor: q.ServiceChargeMinor},
			{Description: "Parts", Quantity: 1, LineTotalMinor: q.PartsChargeMinor},
		} {
			if c.LineTotalMinor > 0 {
				lines = append(lines, c)
			}
		}
	}
	var sum int64
	for _, l := range lines {
		sum += l.LineTotalMinor
	}
	if len(lines) == 0 || sum-q.DiscountMinor+q.TaxMinor != q.TotalMinor {
		return nil
	}
	return lines
}

// Validate enforces financial and structural invariants on a Quotation entity.
func (q Quotation) Validate() error {
	if strings.TrimSpace(q.OrganizationID) == "" {
		return fmt.Errorf("%w: organization_id is required", ErrInvalidQuotation)
	}
	if strings.TrimSpace(q.WorkOrderID) == "" {
		return fmt.Errorf("%w: work_order_id is required", ErrInvalidQuotation)
	}
	if q.Version < 1 {
		return fmt.Errorf("%w: version must be >= 1", ErrInvalidQuotation)
	}
	if !q.Status.Valid() {
		return fmt.Errorf("%w: unsupported status %q", ErrInvalidQuotation, q.Status)
	}
	if len(strings.TrimSpace(q.CurrencyCode)) != 3 {
		return fmt.Errorf("%w: currency_code must be a 3-letter ISO 4217 code", ErrInvalidQuotation)
	}
	if q.ServiceChargeMinor < 0 || q.PartsChargeMinor < 0 || q.SubtotalMinor < 0 || q.DiscountMinor < 0 || q.TaxMinor < 0 || q.TotalMinor < 0 {
		return fmt.Errorf("%w: monetary amounts must be >= 0", ErrInvalidQuotation)
	}
	for _, item := range q.LineItems {
		if strings.TrimSpace(item.Description) == "" {
			return fmt.Errorf("%w: line item description is required", ErrInvalidQuotation)
		}
		if item.Quantity < 1 {
			return fmt.Errorf("%w: line item quantity must be >= 1", ErrInvalidQuotation)
		}
		if item.UnitPriceMinor < 0 || item.LineTotalMinor < 0 {
			return fmt.Errorf("%w: line item amounts must be >= 0", ErrInvalidQuotation)
		}
	}
	return nil
}

// QuotationResponseRecord captures an immutable audit entry for a quotation decision.
type QuotationResponseRecord struct {
	ID             string
	QuotationID    string
	WorkOrderID    string
	OrganizationID string
	Decision       QuotationDecision
	Source         DecisionSource
	Reason         string
	Notes          string
	ActorUserID    string
	RespondedAt    time.Time
}
