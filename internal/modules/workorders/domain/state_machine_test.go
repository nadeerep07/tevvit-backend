package domain

import (
	"errors"
	"testing"
)

func TestWorkOrderStateMachine_HappyPaths(t *testing.T) {
	cases := []struct {
		from   Status
		action Action
		want   Status
	}{
		{StatusReceived, ActionStartInspection, StatusUnderInspection},
		{StatusUnderInspection, ActionIssueQuotation, StatusAwaitingCustomerApproval},
		{StatusAwaitingCustomerApproval, ActionApproveQuotation, StatusApprovedWaitingForService},
		{StatusApprovedWaitingForService, ActionStartService, StatusServiceInProgress},
		{StatusServiceInProgress, ActionCompleteService, StatusReadyForCollection},
		{StatusReadyForCollection, ActionConfirmHandover, StatusDelivered},
		{StatusDelivered, ActionCloseOrder, StatusClosed},
		{StatusAwaitingCustomerApproval, ActionRejectQuotation, StatusCustomerRejected},
		{StatusCustomerRejected, ActionPrepareReturn, StatusReturnPending},
		{StatusReturnPending, ActionConfirmHandover, StatusDelivered},
		{StatusUnderInspection, ActionMarkNotPossible, StatusServiceNotPossible},
		{StatusServiceNotPossible, ActionPrepareReturn, StatusReturnPending},
	}

	for _, tc := range cases {
		got, err := NextStatus(tc.from, tc.action)
		if err != nil {
			t.Errorf("NextStatus(%s, %s) unexpected error: %v", tc.from, tc.action, err)
		}
		if got != tc.want {
			t.Errorf("NextStatus(%s, %s) = %s, want %s", tc.from, tc.action, got, tc.want)
		}
	}
}

func TestWorkOrderStateMachine_ProhibitedTransitions(t *testing.T) {
	prohibited := []struct {
		from   Status
		action Action
	}{
		// Cannot start service before customer approval
		{StatusReceived, ActionStartService},
		{StatusAwaitingCustomerApproval, ActionStartService},
		// Rejected quotation cannot start service or complete
		{StatusCustomerRejected, ActionStartService},
		{StatusCustomerRejected, ActionCompleteService},
		// Non-repairable item cannot close directly without return handover
		{StatusServiceNotPossible, ActionCloseOrder},
		{StatusReturnPending, ActionCloseOrder},
		// Closed and Cancelled are terminal
		{StatusClosed, ActionCancel},
		{StatusCancelled, ActionStartInspection},
	}

	for _, tc := range prohibited {
		if _, err := NextStatus(tc.from, tc.action); !errors.Is(err, ErrInvalidTransition) {
			t.Errorf("expected ErrInvalidTransition for (%s, %s), got: %v", tc.from, tc.action, err)
		}
	}
}
