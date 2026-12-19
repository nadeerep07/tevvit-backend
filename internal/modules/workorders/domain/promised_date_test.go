package domain

import (
	"errors"
	"testing"
	"time"
)

func TestNormalizePromisedDate(t *testing.T) {
	now := time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)
	for raw, want := range map[string]string{"": "", " 2026-12-25 ": "2026-12-25", "2026-12-19": "2026-12-19", "2026-12-18": "2026-12-18"} {
		got, err := NormalizePromisedDate(raw, now)
		if err != nil || got != want {
			t.Errorf("%q = %q, %v; want %q", raw, got, err, want)
		}
	}
	for _, raw := range []string{"2026-12-17", "2029-01-01", "25/12/2026", "2026-02-30", "tomorrow"} {
		if _, err := NormalizePromisedDate(raw, now); !errors.Is(err, ErrInvalidWorkOrder) {
			t.Errorf("%q error = %v, want ErrInvalidWorkOrder", raw, err)
		}
	}
}

func TestWorkStillOpen(t *testing.T) {
	for _, s := range []Status{StatusReceived, StatusServiceInProgress, StatusAwaitingCustomerApproval} {
		if !s.WorkStillOpen() {
			t.Errorf("%s should be open", s)
		}
	}
	for _, s := range []Status{StatusReadyForCollection, StatusDelivered, StatusClosed, StatusCancelled, StatusReturnPending} {
		if s.WorkStillOpen() {
			t.Errorf("%s should not be open", s)
		}
	}
}
