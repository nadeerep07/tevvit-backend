package application

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/tevvit/tevvit-backend/internal/modules/customers/domain"
)

// ListFilter specifies tenant-scoped search and cursor pagination parameters.
type ListFilter struct {
	Query  string
	Phone  string
	Cursor string
	Limit  int
}

// ListResult contains a page of tenant customers and cursor pagination metadata.
type ListResult struct {
	Items      []domain.Customer
	NextCursor string
	HasMore    bool
}

// CustomerRepository defines tenant-scoped persistence for customers.
// Every method requires organizationID to prevent cross-tenant data access.
type CustomerRepository interface {
	Create(ctx context.Context, organizationID string, customer domain.Customer) error
	GetByID(ctx context.Context, organizationID, customerID string) (*domain.Customer, error)
	Update(ctx context.Context, organizationID string, customer domain.Customer) error
	List(ctx context.Context, organizationID string, filter ListFilter) (ListResult, error)
	GetByIdempotencyKey(ctx context.Context, organizationID, key string) (*domain.Customer, error)
	SaveIdempotencyKey(ctx context.Context, organizationID, key, customerID string) error
}

// InMemoryCustomerRepository is a thread-safe, strictly tenant-keyed in-memory CustomerRepository.
type InMemoryCustomerRepository struct {
	mu          sync.RWMutex
	byOrg       map[string]map[string]domain.Customer
	phoneByOrg  map[string]map[string]string
	idempotency map[string]map[string]string
}

// NewInMemoryCustomerRepository constructs an empty tenant-isolated InMemoryCustomerRepository.
func NewInMemoryCustomerRepository() *InMemoryCustomerRepository {
	return &InMemoryCustomerRepository{
		byOrg:       make(map[string]map[string]domain.Customer),
		phoneByOrg:  make(map[string]map[string]string),
		idempotency: make(map[string]map[string]string),
	}
}

// Create stores a new customer strictly under organizationID.
func (r *InMemoryCustomerRepository) Create(_ context.Context, organizationID string, customer domain.Customer) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.byOrg[organizationID] == nil {
		r.byOrg[organizationID] = make(map[string]domain.Customer)
	}
	if r.phoneByOrg[organizationID] == nil {
		r.phoneByOrg[organizationID] = make(map[string]string)
	}

	if _, exists := r.phoneByOrg[organizationID][customer.PhoneE164]; exists {
		return domain.ErrDuplicatePhone
	}

	r.byOrg[organizationID][customer.ID] = customer
	r.phoneByOrg[organizationID][customer.PhoneE164] = customer.ID
	return nil
}

// GetByID retrieves a customer strictly within organizationID.
func (r *InMemoryCustomerRepository) GetByID(_ context.Context, organizationID, customerID string) (*domain.Customer, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgCustomers := r.byOrg[organizationID]
	if orgCustomers == nil {
		return nil, nil
	}
	c, ok := orgCustomers[customerID]
	if !ok {
		return nil, nil
	}
	cp := c
	return &cp, nil
}

// Update modifies an existing customer strictly within organizationID.
func (r *InMemoryCustomerRepository) Update(_ context.Context, organizationID string, customer domain.Customer) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	orgCustomers := r.byOrg[organizationID]
	if orgCustomers == nil {
		return domain.ErrCustomerNotFound
	}
	existing, ok := orgCustomers[customer.ID]
	if !ok {
		return domain.ErrCustomerNotFound
	}

	if existing.PhoneE164 != customer.PhoneE164 {
		if ownerID, taken := r.phoneByOrg[organizationID][customer.PhoneE164]; taken && ownerID != customer.ID {
			return domain.ErrDuplicatePhone
		}
		delete(r.phoneByOrg[organizationID], existing.PhoneE164)
		r.phoneByOrg[organizationID][customer.PhoneE164] = customer.ID
	}

	orgCustomers[customer.ID] = customer
	return nil
}

// List searches and paginates customers strictly within organizationID.
func (r *InMemoryCustomerRepository) List(_ context.Context, organizationID string, filter ListFilter) (ListResult, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	limit := filter.Limit
	if limit <= 0 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}

	orgCustomers := r.byOrg[organizationID]
	if len(orgCustomers) == 0 {
		return ListResult{Items: []domain.Customer{}}, nil
	}

	q := strings.ToLower(strings.TrimSpace(filter.Query))
	phoneQuery, isPhoneQuery := ParsePhoneQuery(q)
	phoneFilter := strings.TrimSpace(filter.Phone)

	matched := make([]domain.Customer, 0, len(orgCustomers))
	for _, c := range orgCustomers {
		if phoneFilter != "" && !strings.Contains(c.PhoneE164, phoneFilter) {
			continue
		}
		if q != "" {
			phoneMatch := strings.Contains(strings.ToLower(c.PhoneE164), q)
			if isPhoneQuery {
				phoneMatch = phoneQuery.Matches(c.PhoneE164)
			}
			if !strings.Contains(strings.ToLower(c.FullName), q) &&
				!phoneMatch &&
				!strings.Contains(strings.ToLower(c.Email), q) {
				continue
			}
		}
		matched = append(matched, c)
	}

	// Deterministic ordering: newest first, tie-break by ID ascending.
	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].CreatedAt.After(matched[j].CreatedAt)
		}
		return matched[i].ID < matched[j].ID
	})

	start := 0
	cursor := strings.TrimSpace(filter.Cursor)
	if cursor != "" {
		found := false
		for i, c := range matched {
			if c.ID == cursor {
				start = i + 1
				found = true
				break
			}
		}
		if !found {
			return ListResult{Items: []domain.Customer{}}, nil
		}
	}

	if start >= len(matched) {
		return ListResult{Items: []domain.Customer{}}, nil
	}

	end := start + limit
	hasMore := false
	if end < len(matched) {
		hasMore = true
	} else {
		end = len(matched)
	}

	pageItems := make([]domain.Customer, end-start)
	copy(pageItems, matched[start:end])

	var nextCursor string
	if hasMore && len(pageItems) > 0 {
		nextCursor = pageItems[len(pageItems)-1].ID
	}

	return ListResult{
		Items:      pageItems,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}

// GetByIdempotencyKey returns the previously created customer for (organizationID, key), if any.
func (r *InMemoryCustomerRepository) GetByIdempotencyKey(_ context.Context, organizationID, key string) (*domain.Customer, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgKeys := r.idempotency[organizationID]
	if orgKeys == nil {
		return nil, nil
	}
	id, ok := orgKeys[key]
	if !ok {
		return nil, nil
	}
	c, ok := r.byOrg[organizationID][id]
	if !ok {
		return nil, nil
	}
	cp := c
	return &cp, nil
}

// SaveIdempotencyKey records an idempotency key mapping scoped to organizationID.
func (r *InMemoryCustomerRepository) SaveIdempotencyKey(_ context.Context, organizationID, key, customerID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.idempotency[organizationID] == nil {
		r.idempotency[organizationID] = make(map[string]string)
	}
	r.idempotency[organizationID][key] = customerID
	return nil
}
