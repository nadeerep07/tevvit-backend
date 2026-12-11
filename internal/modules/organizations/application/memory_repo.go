package application

import (
	"context"
	"slices"
	"strings"
	"sync"

	"github.com/tevvit/tevvit-backend/internal/modules/organizations/domain"
)

// InMemoryOrganizationRepository is a thread-safe OrganizationRepository for local dev and unit tests.
type InMemoryOrganizationRepository struct {
	mu       sync.RWMutex
	byID     map[string]domain.Organization
	idBySlug map[string]string
}

// NewInMemoryOrganizationRepository constructs an empty in-memory organization repository.
func NewInMemoryOrganizationRepository() *InMemoryOrganizationRepository {
	return &InMemoryOrganizationRepository{
		byID:     make(map[string]domain.Organization),
		idBySlug: make(map[string]string),
	}
}

// Create inserts a new organization record, rejecting duplicate slugs.
func (r *InMemoryOrganizationRepository) Create(_ context.Context, org domain.Organization) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	slug := strings.ToLower(strings.TrimSpace(org.Slug))
	if _, exists := r.idBySlug[slug]; exists {
		return domain.ErrOrganizationSlugTaken
	}
	org.Slug = slug
	r.byID[org.ID] = org
	r.idBySlug[slug] = org.ID
	return nil
}

// GetByID retrieves an organization by ID, or nil if not found.
func (r *InMemoryOrganizationRepository) GetByID(_ context.Context, id string) (*domain.Organization, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	org, ok := r.byID[id]
	if !ok {
		return nil, nil
	}
	return &org, nil
}

// GetBySlug retrieves an organization by slug, or nil if not found.
func (r *InMemoryOrganizationRepository) GetBySlug(_ context.Context, slug string) (*domain.Organization, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	id, ok := r.idBySlug[strings.ToLower(strings.TrimSpace(slug))]
	if !ok {
		return nil, nil
	}
	org, ok := r.byID[id]
	if !ok {
		return nil, nil
	}
	return &org, nil
}

// Update replaces an existing organization record.
func (r *InMemoryOrganizationRepository) Update(_ context.Context, org domain.Organization) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if _, ok := r.byID[org.ID]; !ok {
		return domain.ErrOrganizationNotFound
	}
	r.byID[org.ID] = org
	return nil
}

// List returns organizations matching optional status, provisioning status, and search query filters.
func (r *InMemoryOrganizationRepository) List(_ context.Context, filter ListFilter) ([]domain.Organization, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	q := strings.ToLower(strings.TrimSpace(filter.Query))
	out := make([]domain.Organization, 0, len(r.byID))
	for _, org := range r.byID {
		if filter.Status != "" && org.Status != filter.Status {
			continue
		}
		if filter.ProvisioningStatus != "" && org.ProvisioningStatus != filter.ProvisioningStatus {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(org.BusinessName), q) &&
				!strings.Contains(strings.ToLower(org.Slug), q) &&
				!strings.Contains(strings.ToLower(org.OwnerEmail), q) {
				continue
			}
		}
		out = append(out, org)
	}
	slices.SortFunc(out, func(a, b domain.Organization) int {
		if a.CreatedAt.Equal(b.CreatedAt) {
			return strings.Compare(a.ID, b.ID)
		}
		if b.CreatedAt.After(a.CreatedAt) {
			return 1
		}
		return -1
	})
	if filter.Limit > 0 && len(out) > filter.Limit {
		out = out[:filter.Limit]
	}
	return out, nil
}

// ListByIDs returns organizations matching the supplied IDs.
func (r *InMemoryOrganizationRepository) ListByIDs(_ context.Context, ids []string) ([]domain.Organization, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]domain.Organization, 0, len(ids))
	for _, id := range ids {
		if org, ok := r.byID[id]; ok {
			out = append(out, org)
		}
	}
	return out, nil
}
