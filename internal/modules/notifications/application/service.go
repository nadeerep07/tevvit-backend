package application

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/notifications/domain"
)

// NotificationRepository persists and queries tenant-scoped notification outbox records.
type NotificationRepository interface {
	ListByOrganization(ctx context.Context, organizationID, statusFilter string, limit int) (domain.NotificationFeedResult, error)
	RetryByID(ctx context.Context, organizationID, notificationID string, now time.Time) (domain.NotificationFeedItem, error)
	// DismissFailed takes failed messages off the list: one, or all when notificationID is empty.
	DismissFailed(ctx context.Context, organizationID, notificationID, actorUserID string, now time.Time) (int, error)
}

// Service exposes tenant notification feed listing and idempotent retry operations.
type Service struct {
	repo     NotificationRepository
	now      func() time.Time
	messages MessageStore
	msgDeps  MessageDeps
}

// NewService constructs a notifications application service.
func NewService(repo NotificationRepository) *Service {
	if repo == nil {
		repo = NewInMemoryNotificationRepository()
	}
	return &Service{
		repo: repo,
		now:  func() time.Time { return time.Now().UTC() },
	}
}

// ListNotifications lists recent outbox notification jobs for organizationID with optional status filtering.
func (s *Service) ListNotifications(ctx context.Context, organizationID, statusFilter string, limit int) (domain.NotificationFeedResult, error) {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return domain.NotificationFeedResult{Items: []domain.NotificationFeedItem{}}, nil
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	status := strings.ToUpper(strings.TrimSpace(statusFilter))
	res, err := s.repo.ListByOrganization(ctx, orgID, status, limit)
	if err != nil {
		return domain.NotificationFeedResult{}, err
	}
	if res.Items == nil {
		res.Items = []domain.NotificationFeedItem{}
	}
	return res, nil
}

// RetryNotification resets a FAILED or DEAD_LETTER notification back to PENDING idempotently.
func (s *Service) RetryNotification(ctx context.Context, organizationID, notificationID string) (domain.NotificationFeedItem, error) {
	orgID := strings.TrimSpace(organizationID)
	notifID := strings.TrimSpace(notificationID)
	if orgID == "" || notifID == "" {
		return domain.NotificationFeedItem{}, domain.ErrNotificationNotFound
	}
	return s.repo.RetryByID(ctx, orgID, notifID, s.now().UTC())
}

// DismissFailed takes failed messages off the staff's list without sending them: one, or all when
// notificationID is empty. Returns how many were dismissed.
func (s *Service) DismissFailed(ctx context.Context, organizationID, notificationID, actorUserID string) (int, error) {
	orgID := strings.TrimSpace(organizationID)
	if orgID == "" {
		return 0, domain.ErrNotificationNotFound
	}
	return s.repo.DismissFailed(ctx, orgID, strings.TrimSpace(notificationID), actorUserID, s.now().UTC())
}

// InMemoryNotificationRepository provides in-memory parity for tenant notifications feed & retry.
type InMemoryNotificationRepository struct {
	mu    sync.RWMutex
	items map[string]domain.NotificationFeedItem
	order []string
}

// NewInMemoryNotificationRepository constructs an empty InMemoryNotificationRepository.
func NewInMemoryNotificationRepository() *InMemoryNotificationRepository {
	return &InMemoryNotificationRepository{
		items: make(map[string]domain.NotificationFeedItem),
	}
}

// Seed adds or updates a notification feed item for tests/local dev.
func (r *InMemoryNotificationRepository) Seed(organizationID string, item domain.NotificationFeedItem) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := organizationID + "|" + item.ID
	if _, exists := r.items[key]; !exists {
		r.order = append(r.order, key)
	}
	r.items[key] = item
}

func (r *InMemoryNotificationRepository) ListByOrganization(_ context.Context, organizationID, statusFilter string, limit int) (domain.NotificationFeedResult, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	res := domain.NotificationFeedResult{Items: []domain.NotificationFeedItem{}}
	for i := len(r.order) - 1; i >= 0; i-- {
		key := r.order[i]
		if !strings.HasPrefix(key, organizationID+"|") {
			continue
		}
		item := r.items[key]
		if item.Status == "FAILED" || item.Status == "DEAD_LETTER" {
			res.FailedCount++
		}
		if statusFilter == "FAILED" {
			if item.Status != "FAILED" && item.Status != "DEAD_LETTER" {
				continue
			}
		} else if statusFilter != "" && item.Status != statusFilter {
			continue
		}
		res.Total++
		if len(res.Items) < limit {
			res.Items = append(res.Items, item)
		}
	}
	return res, nil
}

// DismissFailed implements NotificationRepository.
func (r *InMemoryNotificationRepository) DismissFailed(_ context.Context, organizationID, notificationID, _ string, now time.Time) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for key, item := range r.items {
		if !strings.HasPrefix(key, organizationID+"|") || (notificationID != "" && item.ID != notificationID) {
			continue
		}
		if item.Status == "FAILED" || item.Status == "DEAD_LETTER" {
			item.Status, item.UpdatedAt = "SKIPPED", now
			r.items[key] = item
			n++
		}
	}
	if notificationID != "" && n == 0 {
		return 0, domain.ErrNotificationNotFound
	}
	return n, nil
}

func (r *InMemoryNotificationRepository) RetryByID(_ context.Context, organizationID, notificationID string, now time.Time) (domain.NotificationFeedItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := organizationID + "|" + notificationID
	item, ok := r.items[key]
	if !ok {
		return domain.NotificationFeedItem{}, domain.ErrNotificationNotFound
	}
	switch item.Status {
	case "FAILED", "DEAD_LETTER":
		item.Status = "PENDING"
		item.LastError = ""
		item.NextAttemptAt = now.UTC()
		item.UpdatedAt = now.UTC()
		r.items[key] = item
		return item, nil
	case "PENDING":
		return item, nil
	default:
		return domain.NotificationFeedItem{}, domain.ErrNotificationNotRetryable
	}
}
