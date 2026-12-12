package domain

import (
	"errors"
	"time"
)

var (
	// ErrNotificationNotFound indicates the requested notification job does not exist in this organization.
	ErrNotificationNotFound = errors.New("notification job not found")
	// ErrNotificationNotRetryable indicates a notification job is already completed or in flight and cannot be retried.
	ErrNotificationNotRetryable = errors.New("notification job cannot be retried in its current status")
)

// NotificationFeedItem represents a tenant-scoped notification outbox entry enriched with work order reference_id.
type NotificationFeedItem struct {
	ID                   string
	EventType            string
	Channel              string
	WorkOrderID          string
	WorkOrderReferenceID string
	RecipientE164        string
	Status               string
	AttemptCount         int
	LastError            string
	NextAttemptAt        time.Time
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

// NotificationFeedResult summarizes recent tenant notification outbox entries and failure counts.
type NotificationFeedResult struct {
	Items       []NotificationFeedItem
	FailedCount int
	Total       int
}
