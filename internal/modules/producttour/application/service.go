package application

import (
	"context"
	"sync"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/producttour/domain"
)

// Repository defines tenant- and user-scoped persistence for Product Tour progress.
type Repository interface {
	ListByUser(ctx context.Context, orgID, userID, appID string) ([]domain.TourProgress, error)
	FindOne(ctx context.Context, orgID, userID, appID, tourID string, version int) (*domain.TourProgress, error)
	Save(ctx context.Context, progress domain.TourProgress) error
}

// Service coordinates authenticated, tenant-isolated Product Tour progress persistence.
type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) ListProgress(ctx context.Context, orgID, userID, appID string) ([]domain.TourProgress, error) {
	if appID != "" {
		if err := domain.ValidateAppID(appID); err != nil {
			return nil, err
		}
	}
	return s.repo.ListByUser(ctx, orgID, userID, appID)
}

func (s *Service) UpsertProgress(ctx context.Context, in domain.UpsertInput) (domain.TourProgress, error) {
	if in.Now.IsZero() {
		in.Now = time.Now().UTC()
	}
	existing, err := s.repo.FindOne(ctx, in.OrganizationID, in.UserID, in.AppID, in.TourID, in.TourVersion)
	if err != nil {
		return domain.TourProgress{}, err
	}
	merged, err := domain.MergeProgress(existing, in)
	if err != nil {
		return domain.TourProgress{}, err
	}
	if err := s.repo.Save(ctx, merged); err != nil {
		return domain.TourProgress{}, err
	}
	return merged, nil
}

// InMemoryRepository provides a thread-safe tenant-isolated repository for unit/HTTP tests
// and local development prior to PostgreSQL wiring in T-201/T-202.
type InMemoryRepository struct {
	mu    sync.RWMutex
	items map[string]domain.TourProgress
}

func NewInMemoryRepository() *InMemoryRepository {
	return &InMemoryRepository{items: make(map[string]domain.TourProgress)}
}

func compositeKey(orgID, userID, appID, tourID string, version int) string {
	return orgID + "|" + userID + "|" + appID + "|" + tourID + "|" + string(rune(version))
}

func (r *InMemoryRepository) ListByUser(_ context.Context, orgID, userID, appID string) ([]domain.TourProgress, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]domain.TourProgress, 0)
	for _, item := range r.items {
		if item.OrganizationID == orgID && item.UserID == userID {
			if appID == "" || item.AppID == appID {
				out = append(out, item)
			}
		}
	}
	return out, nil
}

func (r *InMemoryRepository) FindOne(_ context.Context, orgID, userID, appID, tourID string, version int) (*domain.TourProgress, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	item, ok := r.items[compositeKey(orgID, userID, appID, tourID, version)]
	if !ok {
		return nil, nil
	}
	copyItem := item
	return &copyItem, nil
}

func (r *InMemoryRepository) Save(_ context.Context, progress domain.TourProgress) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[compositeKey(progress.OrganizationID, progress.UserID, progress.AppID, progress.TourID, progress.TourVersion)] = progress
	return nil
}
