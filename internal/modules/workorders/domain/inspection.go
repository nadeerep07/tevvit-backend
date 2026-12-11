package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Sentinel errors for work order inspections.
var (
	ErrInvalidInspection = errors.New("invalid inspection")
)

// Inspection captures technician diagnostic findings and repair feasibility for a work order.
type Inspection struct {
	ID                    string
	WorkOrderID           string
	OrganizationID        string
	PhysicalCondition     string
	Findings              string
	DiagnosticNotes       string
	RepairFeasible        bool
	Reason                string
	EstimatedAmountMinor  int64
	CurrencyCode          string
	AssignedTechnicianID  string
	EstimatedCompletionAt *time.Time
	AttachmentAssetIDs    []string
	RecordedBy            string
	RecordedByName        string
	CreatedAt             time.Time
}

// Validate enforces domain invariants on an Inspection entity.
func (i Inspection) Validate() error {
	if strings.TrimSpace(i.OrganizationID) == "" {
		return fmt.Errorf("%w: organization_id is required", ErrInvalidInspection)
	}
	if strings.TrimSpace(i.WorkOrderID) == "" {
		return fmt.Errorf("%w: work_order_id is required", ErrInvalidInspection)
	}
	if len(strings.TrimSpace(i.Findings)) < 3 {
		return fmt.Errorf("%w: findings must be at least 3 characters", ErrInvalidInspection)
	}
	if i.EstimatedAmountMinor < 0 {
		return fmt.Errorf("%w: estimated_amount_minor must be >= 0", ErrInvalidInspection)
	}
	if i.CurrencyCode != "" && len(strings.TrimSpace(i.CurrencyCode)) != 3 {
		return fmt.Errorf("%w: currency_code must be a 3-letter ISO 4217 code", ErrInvalidInspection)
	}
	return nil
}
