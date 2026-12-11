package domain

import (
	"errors"
	"testing"
)

func TestCanTransitionAndParseTransitionAction(t *testing.T) {
	if !CanTransition(StatusReceived, StatusUnderInspection) {
		t.Errorf("expected RECEIVED -> UNDER_INSPECTION to be allowed")
	}
	if !CanTransition(StatusServiceInProgress, StatusReadyForCollection) {
		t.Errorf("expected SERVICE_IN_PROGRESS -> READY_FOR_COLLECTION to be allowed")
	}
	if CanTransition(StatusReceived, StatusDelivered) {
		t.Errorf("expected RECEIVED -> DELIVERED to be prohibited")
	}
	if CanTransition(StatusClosed, StatusCancelled) {
		t.Errorf("expected CLOSED -> CANCELLED to be prohibited")
	}

	aliases := []struct {
		raw  string
		want Action
	}{
		{"START_INSPECTION", ActionStartInspection},
		{"start_inspection", ActionStartInspection},
		{"MARK_NOT_POSSIBLE", ActionMarkNotPossible},
		{"SEND_QUOTATION", ActionIssueQuotation},
		{"issue_quotation", ActionIssueQuotation},
		{"APPROVE_QUOTATION", ActionApproveQuotation},
		{"REJECT_QUOTATION", ActionRejectQuotation},
		{"START_SERVICE", ActionStartService},
		{"MARK_READY_FOR_COLLECTION", ActionCompleteService},
		{"complete_service", ActionCompleteService},
		{"START_RETURN", ActionPrepareReturn},
		{"prepare_return", ActionPrepareReturn},
		{"DELIVER", ActionConfirmHandover},
		{"confirm_handover", ActionConfirmHandover},
		{"CLOSE", ActionCloseOrder},
		{"close_order", ActionCloseOrder},
		{"CANCEL", ActionCancel},
	}

	for _, tc := range aliases {
		got, err := ParseTransitionAction(tc.raw)
		if err != nil {
			t.Errorf("ParseTransitionAction(%q) unexpected error: %v", tc.raw, err)
		}
		if got != tc.want {
			t.Errorf("ParseTransitionAction(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	if _, err := ParseTransitionAction("ARBITRARY_OVERWRITE"); !errors.Is(err, ErrInvalidAction) {
		t.Errorf("expected ErrInvalidAction for unknown action, got %v", err)
	}
}

func TestServiceCategoryValidate(t *testing.T) {
	valid := ServiceCategory{
		OrganizationID: "org-1",
		Name:           "Home Appliances",
		Code:           "APPLIANCE",
		IsActive:       true,
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid category failed: %v", err)
	}

	bad := valid
	bad.Code = "a"
	if err := bad.Validate(); !errors.Is(err, ErrInvalidServiceCategory) {
		t.Fatalf("expected ErrInvalidServiceCategory for short code, got %v", err)
	}
}
