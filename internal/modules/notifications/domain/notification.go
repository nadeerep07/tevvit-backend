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
	// ErrMessagesUnavailable means customer messages are not configured on this server.
	ErrMessagesUnavailable = errors.New("customer messages are not available")
	// ErrInvalidMessageSettings rejects an invalid settings change or message edit.
	ErrInvalidMessageSettings = errors.New("invalid message settings")
	// ErrMessageNotFound means the message does not exist in this organization.
	ErrMessageNotFound = errors.New("message not found")
	// ErrMessageNotAwaitingReview means the message was already sent or skipped.
	ErrMessageNotAwaitingReview = errors.New("this message was already sent or skipped")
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
