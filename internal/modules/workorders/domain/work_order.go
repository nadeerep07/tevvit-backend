package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// PaymentStatus represents the independent auxiliary payment state of a work order.
type PaymentStatus string

const (
	PaymentUnpaid        PaymentStatus = "UNPAID"
	PaymentPartiallyPaid PaymentStatus = "PARTIALLY_PAID"
	PaymentPaid          PaymentStatus = "PAID"
	PaymentRefunded      PaymentStatus = "REFUNDED"
	PaymentWaived        PaymentStatus = "WAIVED"
)

// Valid reports whether the payment status is recognized.
func (p PaymentStatus) Valid() bool {
	switch p {
	case PaymentUnpaid, PaymentPartiallyPaid, PaymentPaid, PaymentRefunded, PaymentWaived:
		return true
	default:
		return false
	}
}

// WhatsAppMode controls how automated WhatsApp notifications behave for a work order.
type WhatsAppMode string

const (
	WhatsAppModeAuto     WhatsAppMode = "AUTO"
	WhatsAppModeManual   WhatsAppMode = "MANUAL"
	WhatsAppModeDisabled WhatsAppMode = "DISABLED"
)

// Valid reports whether the WhatsApp mode is recognized.
func (m WhatsAppMode) Valid() bool {
	switch m {
	case WhatsAppModeAuto, WhatsAppModeManual, WhatsAppModeDisabled:
		return true
	default:
		return false
	}
}

// ActorType identifies the actor class that executed a work order state transition.
type ActorType string

const (
	ActorTypeStaff            ActorType = "STAFF"
	ActorTypeCustomerWhatsApp ActorType = "CUSTOMER_WHATSAPP"
	ActorTypeCustomerPortal   ActorType = "CUSTOMER_PORTAL"
	ActorTypeSystem           ActorType = "SYSTEM"
)

// TransitionAction represents uppercase canonical command aliases mapped to state machine Actions.
type TransitionAction string

const (
	TransitionStartInspection        TransitionAction = "START_INSPECTION"
	TransitionPreApprovedAtIntake    TransitionAction = "PRE_APPROVED_AT_INTAKE"
	TransitionMarkNotPossible        TransitionAction = "MARK_NOT_POSSIBLE"
	TransitionSendQuotation          TransitionAction = "SEND_QUOTATION"
	TransitionApproveQuotation       TransitionAction = "APPROVE_QUOTATION"
	TransitionRejectQuotation        TransitionAction = "REJECT_QUOTATION"
	TransitionReviseQuotation        TransitionAction = "ISSUE_REVISED_QUOTATION"
	TransitionStartService           TransitionAction = "START_SERVICE"
	TransitionMarkReadyForCollection TransitionAction = "MARK_READY_FOR_COLLECTION"
	TransitionStartReturn            TransitionAction = "START_RETURN"
	TransitionDeliver                TransitionAction = "DELIVER"
	TransitionClose                  TransitionAction = "CLOSE"
	TransitionCancel                 TransitionAction = "CANCEL"
)

// Sentinel errors for the work orders domain.
var (
	ErrWorkOrderNotFound    = errors.New("work order not found")
	ErrInvalidWorkOrder     = errors.New("invalid work order")
	ErrVersionConflict      = errors.New("work order version conflict")
	ErrInvalidAction        = errors.New("invalid work order transition action")
	ErrSubscriptionReadOnly = errors.New("organization subscription does not permit write operations")
)

// ValidStatus reports whether s is a recognized Work Order lifecycle status.
func ValidStatus(s Status) bool {
	switch s {
	case StatusReceived,
		StatusUnderInspection,
		StatusServiceNotPossible,
		StatusAwaitingCustomerApproval,
		StatusApprovedWaitingForService,
		StatusServiceInProgress,
		StatusReadyForCollection,
		StatusCustomerRejected,
		StatusReturnPending,
		StatusDelivered,
		StatusClosed,
		StatusCancelled:
		return true
	default:
		return false
	}
}

// CanTransition reports whether the authoritative Work Order state machine allows transitioning from -> to.
func CanTransition(from, to Status) bool {
	for key, target := range allowedTransitions {
		if key.from == from && target == to {
			return true
		}
	}
	return false
}

// ParseTransitionAction maps both OpenAPI lowercase action names (e.g. "start_inspection")
// and uppercase TransitionAction command names (e.g. "START_INSPECTION", "SEND_QUOTATION",
// "MARK_READY_FOR_COLLECTION", "START_RETURN", "DELIVER", "CLOSE", "CANCEL") to the authoritative Action.
func ParseTransitionAction(raw string) (Action, error) {
	normalized := strings.ToUpper(strings.TrimSpace(raw))
	switch normalized {
	case "START_INSPECTION":
		return ActionStartInspection, nil
	case "PRE_APPROVED_AT_INTAKE":
		return ActionPreApprovedAtIntake, nil
	case "MARK_NOT_POSSIBLE":
		return ActionMarkNotPossible, nil
	case "SEND_QUOTATION", "ISSUE_QUOTATION":
		return ActionIssueQuotation, nil
	case "APPROVE_QUOTATION":
		return ActionApproveQuotation, nil
	case "REJECT_QUOTATION":
		return ActionRejectQuotation, nil
	case "ISSUE_REVISED_QUOTATION", "REVISE_QUOTATION":
		return ActionIssueRevisedQuotation, nil
	case "CONTINUE_AGREED_PRICE":
		return ActionContinueAgreedPrice, nil
	case "START_SERVICE":
		return ActionStartService, nil
	case "MARK_READY_FOR_COLLECTION", "COMPLETE_SERVICE":
		return ActionCompleteService, nil
	case "START_RETURN", "PREPARE_RETURN":
		return ActionPrepareReturn, nil
	case "DELIVER", "CONFIRM_HANDOVER":
		return ActionConfirmHandover, nil
	case "CLOSE", "CLOSE_ORDER":
		return ActionCloseOrder, nil
	case "CANCEL":
		return ActionCancel, nil
	default:
		return "", fmt.Errorf("%w: unsupported action %q", ErrInvalidAction, raw)
	}
}

// TransitionRecord captures an immutable audit entry in a work order's status timeline.
type TransitionRecord struct {
	ID          string
	FromStatus  *Status
	ToStatus    Status
	Action      Action
	ActorUserID string
	ActorName   string
	ActorType   ActorType
	Reason      string
	Notes       string
	CreatedAt   time.Time
}

// WorkOrder represents a tenant-scoped repair/service job aggregate.
// Monetary values are strictly stored in integer minor units alongside an ISO 4217 currency code.
type WorkOrder struct {
	ID                   string
	OrganizationID       string
	ReferenceID          string
	CustomerID           string
	CategoryID           string
	AssignedTechnicianID string
	// AssignedTechnicianName is filled when a single order is loaded.
	AssignedTechnicianName string
	Status                 Status
	PaymentStatus          PaymentStatus
	WhatsAppMode           WhatsAppMode
	ItemName               string
	Brand                  string
	Model                  string
	SerialNumber           string
	ReportedIssue          string
	Notes                  string
	CustomFields           map[string]any
	AgreedAmountMinor      int64
	PaidAmountMinor        int64
	CurrencyCode           string
	// PromisedOn is the day (YYYY-MM-DD, shop timezone) the item was promised to be ready; empty when none.
	PromisedOn string
	Version    int
	CreatedBy  string
	CreatedAt  time.Time
	UpdatedAt  time.Time
	History    []TransitionRecord
}

// BalanceDueMinor returns the non-negative remaining balance in minor units.
func (w WorkOrder) BalanceDueMinor() int64 {
	if w.AgreedAmountMinor <= w.PaidAmountMinor {
		return 0
	}
	return w.AgreedAmountMinor - w.PaidAmountMinor
}

// Validate enforces domain invariants on a WorkOrder aggregate.
func (w WorkOrder) Validate() error {
	if strings.TrimSpace(w.OrganizationID) == "" {
		return fmt.Errorf("%w: organization_id is required", ErrInvalidWorkOrder)
	}
	if strings.TrimSpace(w.ReferenceID) == "" {
		return fmt.Errorf("%w: reference_id is required", ErrInvalidWorkOrder)
	}
	if strings.TrimSpace(w.CustomerID) == "" {
		return fmt.Errorf("%w: customer_id is required", ErrInvalidWorkOrder)
	}
	if strings.TrimSpace(w.CategoryID) == "" {
		return fmt.Errorf("%w: category_id is required", ErrInvalidWorkOrder)
	}
	if strings.TrimSpace(w.ItemName) == "" {
		return fmt.Errorf("%w: item_name is required", ErrInvalidWorkOrder)
	}
	if strings.TrimSpace(w.ReportedIssue) == "" {
		return fmt.Errorf("%w: reported_issue is required", ErrInvalidWorkOrder)
	}
	if !ValidStatus(w.Status) {
		return fmt.Errorf("%w: unsupported status %q", ErrInvalidWorkOrder, w.Status)
	}
	if !w.PaymentStatus.Valid() {
		return fmt.Errorf("%w: unsupported payment_status %q", ErrInvalidWorkOrder, w.PaymentStatus)
	}
	if !w.WhatsAppMode.Valid() {
		return fmt.Errorf("%w: unsupported whatsapp_mode %q", ErrInvalidWorkOrder, w.WhatsAppMode)
	}
	if w.AgreedAmountMinor < 0 || w.PaidAmountMinor < 0 {
		return fmt.Errorf("%w: monetary amounts must be >= 0", ErrInvalidWorkOrder)
	}
	if len(w.CurrencyCode) != 3 {
		return fmt.Errorf("%w: currency_code must be a 3-letter ISO 4217 code", ErrInvalidWorkOrder)
	}
	if w.Version < 1 {
		return fmt.Errorf("%w: version must be >= 1", ErrInvalidWorkOrder)
	}
	return nil
}
