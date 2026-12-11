package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// HandoverType distinguishes repaired item delivery from non-repairable/rejected return.
type HandoverType string

const (
	HandoverTypeDelivered          HandoverType = "DELIVERED"
	HandoverTypeDeliveredRepaired  HandoverType = "DELIVERED_REPAIRED"
	HandoverTypeReturnedUnrepaired HandoverType = "RETURNED_UNREPAIRED"
	HandoverTypeReturnedRejected   HandoverType = "RETURNED_REJECTED"
)

// Valid reports whether the handover type is recognized.
func (h HandoverType) Valid() bool {
	switch h {
	case HandoverTypeDelivered,
		HandoverTypeDeliveredRepaired,
		HandoverTypeReturnedUnrepaired,
		HandoverTypeReturnedRejected:
		return true
	default:
		return false
	}
}

// IsDelivery reports whether this handover type represents a repaired delivery (requiring READY_FOR_COLLECTION).
func (h HandoverType) IsDelivery() bool {
	return h == HandoverTypeDelivered || h == HandoverTypeDeliveredRepaired
}

// IsReturn reports whether this handover type represents returning an unrepaired/rejected item (requiring RETURN_PENDING).
func (h HandoverType) IsReturn() bool {
	return h == HandoverTypeReturnedUnrepaired || h == HandoverTypeReturnedRejected
}

// Sentinel errors for work order handover.
var (
	ErrInvalidHandover         = errors.New("invalid handover")
	ErrHandoverAlreadyRecorded = errors.New("handover already recorded for work order")
)

// Handover records the physical return/delivery of a serviced item to the customer.
type Handover struct {
	ID                   string
	WorkOrderID          string
	OrganizationID       string
	HandoverType         HandoverType
	RecipientName        string
	RecipientPhone       string
	IDVerificationNote   string
	CustomerAcknowledged bool
	Notes                string
	HandedOverBy         string
	HandedOverByName     string
	HandedOverAt         time.Time
}

// Validate enforces domain invariants on a Handover entity.
func (h Handover) Validate() error {
	if strings.TrimSpace(h.OrganizationID) == "" {
		return fmt.Errorf("%w: organization_id is required", ErrInvalidHandover)
	}
	if strings.TrimSpace(h.WorkOrderID) == "" {
		return fmt.Errorf("%w: work_order_id is required", ErrInvalidHandover)
	}
	if !h.HandoverType.Valid() {
		return fmt.Errorf("%w: unsupported handover_type %q", ErrInvalidHandover, h.HandoverType)
	}
	if len(strings.TrimSpace(h.RecipientName)) < 2 {
		return fmt.Errorf("%w: recipient_name must be at least 2 characters", ErrInvalidHandover)
	}
	return nil
}
