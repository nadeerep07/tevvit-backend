package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Status represents a user's progress on a specific versioned Product Tour.
type Status string

const (
	StatusNotStarted Status = "NOT_STARTED"
	StatusInProgress Status = "IN_PROGRESS"
	StatusCompleted  Status = "COMPLETED"
	StatusSkipped    Status = "SKIPPED"
)

var (
	ErrInvalidAppID   = errors.New("invalid app_id")
	ErrInvalidTourID  = errors.New("invalid tour_id")
	ErrInvalidVersion = errors.New("tour_version must be >= 1")
	ErrInvalidStatus  = errors.New("invalid product tour status")
	ErrMissingUser    = errors.New("authenticated user_id is required")
)

var tourIDPattern = regexp.MustCompile(`^[a-z0-9]+(\.[a-z0-9_-]+)+$`)

// TourProgress stores a single user's progress for a versioned tour inside one org/app scope.
type TourProgress struct {
	UserID              string     `json:"user_id"`
	OrganizationID      string     `json:"organization_id,omitempty"`
	AppID               string     `json:"app_id"`
	TourID              string     `json:"tour_id"`
	TourVersion         int        `json:"tour_version"`
	Status              Status     `json:"status"`
	LastCompletedStepID string     `json:"last_completed_step_id,omitempty"`
	StartedAt           *time.Time `json:"started_at,omitempty"`
	CompletedAt         *time.Time `json:"completed_at,omitempty"`
	SkippedAt           *time.Time `json:"skipped_at,omitempty"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

// UpsertInput validates and normalizes an idempotent progress update.
type UpsertInput struct {
	UserID              string
	OrganizationID      string
	AppID               string
	TourID              string
	TourVersion         int
	Status              Status
	LastCompletedStepID string
	Now                 time.Time
}

func ValidateAppID(appID string) error {
	switch appID {
	case "shop_web", "owner_admin", "super_admin", "mobile":
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidAppID, appID)
	}
}

func ValidateStatus(s Status) error {
	switch s {
	case StatusNotStarted, StatusInProgress, StatusCompleted, StatusSkipped:
		return nil
	default:
		return fmt.Errorf("%w: %q", ErrInvalidStatus, s)
	}
}

// MergeProgress applies an idempotent update on top of any existing progress record.
func MergeProgress(existing *TourProgress, in UpsertInput) (TourProgress, error) {
	if strings.TrimSpace(in.UserID) == "" {
		return TourProgress{}, ErrMissingUser
	}
	if err := ValidateAppID(in.AppID); err != nil {
		return TourProgress{}, err
	}
	if !tourIDPattern.MatchString(in.TourID) {
		return TourProgress{}, fmt.Errorf("%w: %q", ErrInvalidTourID, in.TourID)
	}
	if in.TourVersion < 1 {
		return TourProgress{}, ErrInvalidVersion
	}
	if err := ValidateStatus(in.Status); err != nil {
		return TourProgress{}, err
	}

	now := in.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}

	next := TourProgress{
		UserID:              in.UserID,
		OrganizationID:      in.OrganizationID,
		AppID:               in.AppID,
		TourID:              in.TourID,
		TourVersion:         in.TourVersion,
		Status:              in.Status,
		LastCompletedStepID: strings.TrimSpace(in.LastCompletedStepID),
		UpdatedAt:           now,
	}

	if existing != nil {
		next.StartedAt = existing.StartedAt
		next.CompletedAt = existing.CompletedAt
		next.SkippedAt = existing.SkippedAt
		// Replaying a finished tour, or a late step update, must not reopen it.
		finished := existing.Status == StatusCompleted || existing.Status == StatusSkipped
		if finished && (in.Status == StatusInProgress || in.Status == StatusNotStarted) {
			next.Status = existing.Status
		}
	}

	if next.StartedAt == nil && (in.Status == StatusInProgress || in.Status == StatusCompleted || in.Status == StatusSkipped) {
		t := now
		next.StartedAt = &t
	}
	if in.Status == StatusCompleted && next.CompletedAt == nil {
		t := now
		next.CompletedAt = &t
	}
	if in.Status == StatusSkipped && next.SkippedAt == nil {
		t := now
		next.SkippedAt = &t
	}

	return next, nil
}
