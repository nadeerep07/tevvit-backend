package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// PromisedDateLayout is the calendar-day format used for WorkOrder.PromisedOn.
const PromisedDateLayout = "2006-01-02"

// ErrPromisedDateLocked is returned when the work on an order is already finished or cancelled.
var ErrPromisedDateLocked = errors.New("the promised date can only be changed while the work is still open")

// WorkStillOpen reports whether the shop still has work to do, so a promised date still matters.
func (s Status) WorkStillOpen() bool {
	switch s {
	case StatusReceived, StatusUnderInspection, StatusAwaitingCustomerApproval,
		StatusApprovedWaitingForService, StatusServiceInProgress:
		return true
	default:
		return false
	}
}

// NormalizePromisedDate validates a YYYY-MM-DD day. Empty means "no promise". The check for past
// days allows one day of slack because now is UTC and the shop may be in any timezone.
func NormalizePromisedDate(raw string, now time.Time) (string, error) {
	day := strings.TrimSpace(raw)
	if day == "" {
		return "", nil
	}
	parsed, err := time.Parse(PromisedDateLayout, day)
	if err != nil {
		return "", fmt.Errorf("%w: promised_on must be a date like 2026-12-31", ErrInvalidWorkOrder)
	}
	today := now.UTC().Truncate(24 * time.Hour)
	if parsed.Before(today.AddDate(0, 0, -1)) {
		return "", fmt.Errorf("%w: promised_on cannot be in the past", ErrInvalidWorkOrder)
	}
	if parsed.After(today.AddDate(2, 0, 0)) {
		return "", fmt.Errorf("%w: promised_on is too far in the future", ErrInvalidWorkOrder)
	}
	return day, nil
}
