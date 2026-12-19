package domain

import (
	"errors"
	"fmt"
)

// Status represents the authoritative server-side Work Order lifecycle status.
type Status string

const (
	StatusReceived                  Status = "RECEIVED"
	StatusUnderInspection           Status = "UNDER_INSPECTION"
	StatusServiceNotPossible        Status = "SERVICE_NOT_POSSIBLE"
	StatusAwaitingCustomerApproval  Status = "AWAITING_CUSTOMER_APPROVAL"
	StatusApprovedWaitingForService Status = "APPROVED_WAITING_FOR_SERVICE"
	StatusServiceInProgress         Status = "SERVICE_IN_PROGRESS"
	StatusReadyForCollection        Status = "READY_FOR_COLLECTION"
	StatusCustomerRejected          Status = "CUSTOMER_REJECTED"
	StatusReturnPending             Status = "RETURN_PENDING"
	StatusDelivered                 Status = "DELIVERED"
	StatusClosed                    Status = "CLOSED"
	StatusCancelled                 Status = "CANCELLED"
)

// Action represents an explicit state transition command.
type Action string

const (
	ActionStartInspection       Action = "start_inspection"
	ActionPreApprovedAtIntake   Action = "pre_approved_at_intake"
	ActionMarkNotPossible       Action = "mark_not_possible"
	ActionIssueQuotation        Action = "issue_quotation"
	ActionApproveQuotation      Action = "approve_quotation"
	ActionRejectQuotation       Action = "reject_quotation"
	ActionIssueRevisedQuotation Action = "issue_revised_quotation"
	// ActionContinueAgreedPrice goes on with the earlier approved price after a later one was declined.
	ActionContinueAgreedPrice Action = "continue_agreed_price"
	ActionStartService        Action = "start_service"
	ActionCompleteService     Action = "complete_service"
	ActionPrepareReturn       Action = "prepare_return"
	ActionConfirmHandover     Action = "confirm_handover"
	ActionCloseOrder          Action = "close_order"
	ActionCancel              Action = "cancel"
)

// ErrInvalidTransition is returned whenever a requested transition violates the Work Order state machine.
var ErrInvalidTransition = errors.New("invalid work order state transition")

type transitionKey struct {
	from   Status
	action Action
}

var allowedTransitions = map[transitionKey]Status{
	{StatusReceived, ActionStartInspection}:                        StatusUnderInspection,
	{StatusReceived, ActionPreApprovedAtIntake}:                    StatusApprovedWaitingForService,
	{StatusReceived, ActionCancel}:                                 StatusCancelled,
	{StatusUnderInspection, ActionMarkNotPossible}:                 StatusServiceNotPossible,
	{StatusUnderInspection, ActionIssueQuotation}:                  StatusAwaitingCustomerApproval,
	{StatusUnderInspection, ActionCancel}:                          StatusCancelled,
	{StatusServiceNotPossible, ActionPrepareReturn}:                StatusReturnPending,
	{StatusAwaitingCustomerApproval, ActionApproveQuotation}:       StatusApprovedWaitingForService,
	{StatusAwaitingCustomerApproval, ActionRejectQuotation}:        StatusCustomerRejected,
	{StatusAwaitingCustomerApproval, ActionIssueRevisedQuotation}:  StatusAwaitingCustomerApproval,
	{StatusAwaitingCustomerApproval, ActionCancel}:                 StatusCancelled,
	{StatusCustomerRejected, ActionPrepareReturn}:                  StatusReturnPending,
	{StatusCustomerRejected, ActionIssueRevisedQuotation}:          StatusAwaitingCustomerApproval,
	{StatusCustomerRejected, ActionContinueAgreedPrice}:            StatusApprovedWaitingForService,
	{StatusApprovedWaitingForService, ActionStartService}:          StatusServiceInProgress,
	{StatusApprovedWaitingForService, ActionIssueRevisedQuotation}: StatusAwaitingCustomerApproval,
	{StatusApprovedWaitingForService, ActionCancel}:                StatusCancelled,
	{StatusServiceInProgress, ActionIssueRevisedQuotation}:         StatusAwaitingCustomerApproval,
	{StatusServiceInProgress, ActionMarkNotPossible}:               StatusServiceNotPossible,
	{StatusServiceInProgress, ActionCompleteService}:               StatusReadyForCollection,
	{StatusReadyForCollection, ActionConfirmHandover}:              StatusDelivered,
	{StatusReturnPending, ActionConfirmHandover}:                   StatusDelivered,
	{StatusDelivered, ActionCloseOrder}:                            StatusClosed,
}

// NextStatus validates and returns the resulting Work Order status for a given current status and action.
func NextStatus(current Status, action Action) (Status, error) {
	next, ok := allowedTransitions[transitionKey{from: current, action: action}]
	if !ok {
		return "", fmt.Errorf("%w: action %q is not permitted from status %q", ErrInvalidTransition, action, current)
	}
	return next, nil
}
