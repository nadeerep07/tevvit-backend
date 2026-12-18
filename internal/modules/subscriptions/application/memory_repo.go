package application

import (
	"context"
	"slices"
	"sync"

	"github.com/tevvit/tevvit-backend/internal/modules/subscriptions/domain"
)

// InMemorySubscriptionRepository is a thread-safe SubscriptionRepository for local dev and unit tests.
type InMemorySubscriptionRepository struct {
	mu      sync.RWMutex
	byOrgID map[string][]domain.SubscriptionAgreement
	byID    map[string]domain.SubscriptionAgreement
}

// NewInMemorySubscriptionRepository constructs an empty in-memory subscription repository.
func NewInMemorySubscriptionRepository() *InMemorySubscriptionRepository {
	return &InMemorySubscriptionRepository{
		byOrgID: make(map[string][]domain.SubscriptionAgreement),
		byID:    make(map[string]domain.SubscriptionAgreement),
	}
}

// Create stores a new versioned subscription agreement snapshot.
func (r *InMemorySubscriptionRepository) Create(_ context.Context, ag domain.SubscriptionAgreement) (domain.SubscriptionAgreement, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if ag.IdempotencyKey != "" {
		for _, existing := range r.byOrgID[ag.OrganizationID] {
			if existing.IdempotencyKey == ag.IdempotencyKey {
				return cloneAgreement(existing), nil
			}
		}
	}
	ag.Version = len(r.byOrgID[ag.OrganizationID]) + 1

	cp := cloneAgreement(ag)
	r.byOrgID[ag.OrganizationID] = append(r.byOrgID[ag.OrganizationID], cp)
	r.byID[ag.ID] = cp
	return cloneAgreement(cp), nil
}

// GetLatestByOrganization returns the highest-version agreement for an organization, or nil if none exists.
func (r *InMemorySubscriptionRepository) GetLatestByOrganization(_ context.Context, organizationID string) (*domain.SubscriptionAgreement, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	list := r.byOrgID[organizationID]
	if len(list) == 0 {
		return nil, nil
	}
	latest := list[0]
	for _, ag := range list[1:] {
		if ag.Version >= latest.Version {
			latest = ag
		}
	}
	cp := cloneAgreement(latest)
	return &cp, nil
}

// ListByOrganization returns all versioned agreements for an organization, newest version first.
func (r *InMemorySubscriptionRepository) ListByOrganization(_ context.Context, organizationID string) ([]domain.SubscriptionAgreement, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	list := r.byOrgID[organizationID]
	out := make([]domain.SubscriptionAgreement, len(list))
	for i, ag := range list {
		out[i] = cloneAgreement(ag)
	}
	slices.SortFunc(out, func(a, b domain.SubscriptionAgreement) int {
		return b.Version - a.Version
	})
	return out, nil
}

func cloneAgreement(ag domain.SubscriptionAgreement) domain.SubscriptionAgreement {
	cp := ag
	if ag.EnabledModules != nil {
		cp.EnabledModules = make([]string, len(ag.EnabledModules))
		copy(cp.EnabledModules, ag.EnabledModules)
	}
	if ag.FeatureFlags != nil {
		cp.FeatureFlags = make(map[string]bool, len(ag.FeatureFlags))
		for k, v := range ag.FeatureFlags {
			cp.FeatureFlags[k] = v
		}
	}
	if ag.GraceEndsAt != nil {
		t := *ag.GraceEndsAt
		cp.GraceEndsAt = &t
	}
	return cp
}
