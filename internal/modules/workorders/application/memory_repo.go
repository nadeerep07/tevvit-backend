package application

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
)

// ServiceCategoryListFilter specifies search and pagination options for listing service categories.
type ServiceCategoryListFilter struct {
	IsActive *bool
	Query    string
	Cursor   string
	Limit    int
}

// ServiceCategoryListResult contains a page of tenant service categories.
type ServiceCategoryListResult struct {
	Items      []domain.ServiceCategory
	NextCursor string
	HasMore    bool
}

// ServiceCategoryRepository defines tenant-scoped persistence for service categories.
type ServiceCategoryRepository interface {
	Create(ctx context.Context, organizationID string, cat domain.ServiceCategory) error
	GetByID(ctx context.Context, organizationID, categoryID string) (*domain.ServiceCategory, error)
	Update(ctx context.Context, organizationID string, cat domain.ServiceCategory) error
	List(ctx context.Context, organizationID string, filter ServiceCategoryListFilter) (ServiceCategoryListResult, error)
	GetByIdempotencyKey(ctx context.Context, organizationID, key string) (*domain.ServiceCategory, error)
	SaveIdempotencyKey(ctx context.Context, organizationID, key, categoryID string) error
}

// InMemoryServiceCategoryRepository is a thread-safe, tenant-keyed in-memory ServiceCategoryRepository.
type InMemoryServiceCategoryRepository struct {
	mu          sync.RWMutex
	byOrg       map[string]map[string]domain.ServiceCategory
	codeByOrg   map[string]map[string]string
	idempotency map[string]map[string]string
}

// NewInMemoryServiceCategoryRepository constructs an empty tenant-isolated ServiceCategoryRepository.
func NewInMemoryServiceCategoryRepository() *InMemoryServiceCategoryRepository {
	return &InMemoryServiceCategoryRepository{
		byOrg:       make(map[string]map[string]domain.ServiceCategory),
		codeByOrg:   make(map[string]map[string]string),
		idempotency: make(map[string]map[string]string),
	}
}

func (r *InMemoryServiceCategoryRepository) Create(_ context.Context, organizationID string, cat domain.ServiceCategory) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.byOrg[organizationID] == nil {
		r.byOrg[organizationID] = make(map[string]domain.ServiceCategory)
	}
	if r.codeByOrg[organizationID] == nil {
		r.codeByOrg[organizationID] = make(map[string]string)
	}

	upperCode := strings.ToUpper(cat.Code)
	if _, exists := r.codeByOrg[organizationID][upperCode]; exists {
		return domain.ErrDuplicateCategoryCode
	}

	r.byOrg[organizationID][cat.ID] = cloneServiceCategory(cat)
	r.codeByOrg[organizationID][upperCode] = cat.ID
	return nil
}

func (r *InMemoryServiceCategoryRepository) GetByID(_ context.Context, organizationID, categoryID string) (*domain.ServiceCategory, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgCats := r.byOrg[organizationID]
	if orgCats == nil {
		return nil, nil
	}
	cat, ok := orgCats[categoryID]
	if !ok {
		return nil, nil
	}
	cp := cloneServiceCategory(cat)
	return &cp, nil
}

func (r *InMemoryServiceCategoryRepository) Update(_ context.Context, organizationID string, cat domain.ServiceCategory) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	orgCats := r.byOrg[organizationID]
	if orgCats == nil {
		return domain.ErrServiceCategoryNotFound
	}
	existing, ok := orgCats[cat.ID]
	if !ok {
		return domain.ErrServiceCategoryNotFound
	}

	oldCode := strings.ToUpper(existing.Code)
	newCode := strings.ToUpper(cat.Code)
	if oldCode != newCode {
		if ownerID, taken := r.codeByOrg[organizationID][newCode]; taken && ownerID != cat.ID {
			return domain.ErrDuplicateCategoryCode
		}
		delete(r.codeByOrg[organizationID], oldCode)
		r.codeByOrg[organizationID][newCode] = cat.ID
	}

	orgCats[cat.ID] = cloneServiceCategory(cat)
	return nil
}

func (r *InMemoryServiceCategoryRepository) List(_ context.Context, organizationID string, filter ServiceCategoryListFilter) (ServiceCategoryListResult, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	limit := normalizeLimit(filter.Limit)
	orgCats := r.byOrg[organizationID]
	if len(orgCats) == 0 {
		return ServiceCategoryListResult{Items: []domain.ServiceCategory{}}, nil
	}

	q := strings.ToLower(strings.TrimSpace(filter.Query))
	matched := make([]domain.ServiceCategory, 0, len(orgCats))
	for _, c := range orgCats {
		if filter.IsActive != nil && c.IsActive != *filter.IsActive {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(c.Name), q) &&
				!strings.Contains(strings.ToLower(c.Code), q) &&
				!strings.Contains(strings.ToLower(c.Description), q) {
				continue
			}
		}
		matched = append(matched, cloneServiceCategory(c))
	}

	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].CreatedAt.After(matched[j].CreatedAt)
		}
		return matched[i].ID < matched[j].ID
	})

	start := 0
	if cursor := strings.TrimSpace(filter.Cursor); cursor != "" {
		found := false
		for i, c := range matched {
			if c.ID == cursor {
				start = i + 1
				found = true
				break
			}
		}
		if !found {
			return ServiceCategoryListResult{Items: []domain.ServiceCategory{}}, nil
		}
	}
	if start >= len(matched) {
		return ServiceCategoryListResult{Items: []domain.ServiceCategory{}}, nil
	}

	end := start + limit
	hasMore := false
	if end < len(matched) {
		hasMore = true
	} else {
		end = len(matched)
	}

	pageItems := matched[start:end]
	var nextCursor string
	if hasMore && len(pageItems) > 0 {
		nextCursor = pageItems[len(pageItems)-1].ID
	}

	return ServiceCategoryListResult{
		Items:      pageItems,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}

func (r *InMemoryServiceCategoryRepository) GetByIdempotencyKey(_ context.Context, organizationID, key string) (*domain.ServiceCategory, error) {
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
	cat, ok := r.byOrg[organizationID][id]
	if !ok {
		return nil, nil
	}
	cp := cloneServiceCategory(cat)
	return &cp, nil
}

func (r *InMemoryServiceCategoryRepository) SaveIdempotencyKey(_ context.Context, organizationID, key, categoryID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.idempotency[organizationID] == nil {
		r.idempotency[organizationID] = make(map[string]string)
	}
	r.idempotency[organizationID][key] = categoryID
	return nil
}

// WorkOrderListFilter specifies tenant-scoped filtering and cursor pagination options.
type WorkOrderListFilter struct {
	Status               domain.Status
	PaymentStatus        domain.PaymentStatus
	CustomerID           string
	CategoryID           string
	AssignedTechnicianID string
	Query                string
	Cursor               string
	Limit                int
}

// WorkOrderListResult contains a page of tenant work orders.
type WorkOrderListResult struct {
	Items      []domain.WorkOrder
	NextCursor string
	HasMore    bool
}

// WorkOrderRepository defines tenant-scoped persistence, atomic sequences, optimistic concurrency,
// and idempotency storage for work orders.
type WorkOrderRepository interface {
	NextSequence(ctx context.Context, organizationID, entityType, scopeKey string) (int64, error)
	Create(ctx context.Context, organizationID string, wo domain.WorkOrder) error
	GetByID(ctx context.Context, organizationID, workOrderID string) (*domain.WorkOrder, error)
	UpdateWithVersion(ctx context.Context, organizationID string, wo domain.WorkOrder, expectedVersion int) error
	List(ctx context.Context, organizationID string, filter WorkOrderListFilter) (WorkOrderListResult, error)
	GetCreateIdempotency(ctx context.Context, organizationID, key string) (*domain.WorkOrder, error)
	SaveCreateIdempotency(ctx context.Context, organizationID, key, workOrderID string) error
	GetTransitionIdempotency(ctx context.Context, organizationID, workOrderID, key string) (*domain.WorkOrder, error)
	SaveTransitionIdempotency(ctx context.Context, organizationID, workOrderID, key string, snapshot domain.WorkOrder) error
}

// InMemoryWorkOrderRepository is a thread-safe, strictly tenant-keyed in-memory WorkOrderRepository.
type InMemoryWorkOrderRepository struct {
	mu           sync.RWMutex
	byOrg        map[string]map[string]domain.WorkOrder
	sequences    map[string]int64
	createIdem   map[string]map[string]string
	transactIdem map[string]map[string]domain.WorkOrder
}

// NewInMemoryWorkOrderRepository constructs an empty tenant-isolated InMemoryWorkOrderRepository.
func NewInMemoryWorkOrderRepository() *InMemoryWorkOrderRepository {
	return &InMemoryWorkOrderRepository{
		byOrg:        make(map[string]map[string]domain.WorkOrder),
		sequences:    make(map[string]int64),
		createIdem:   make(map[string]map[string]string),
		transactIdem: make(map[string]map[string]domain.WorkOrder),
	}
}

// NextSequence atomically increments and returns the next sequence counter for (organizationID, entityType, scopeKey).
func (r *InMemoryWorkOrderRepository) NextSequence(_ context.Context, organizationID, entityType, scopeKey string) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	seqKey := organizationID + "|" + entityType + "|" + scopeKey
	r.sequences[seqKey]++
	return r.sequences[seqKey], nil
}

// Create stores a new work order strictly under organizationID.
func (r *InMemoryWorkOrderRepository) Create(_ context.Context, organizationID string, wo domain.WorkOrder) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.byOrg[organizationID] == nil {
		r.byOrg[organizationID] = make(map[string]domain.WorkOrder)
	}
	r.byOrg[organizationID][wo.ID] = cloneWorkOrder(wo)
	return nil
}

// GetByID retrieves a work order strictly within organizationID.
func (r *InMemoryWorkOrderRepository) GetByID(_ context.Context, organizationID, workOrderID string) (*domain.WorkOrder, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgOrders := r.byOrg[organizationID]
	if orgOrders == nil {
		return nil, nil
	}
	wo, ok := orgOrders[workOrderID]
	if !ok {
		return nil, nil
	}
	cp := cloneWorkOrder(wo)
	return &cp, nil
}

// UpdateWithVersion atomically enforces optimistic concurrency on version within organizationID.
func (r *InMemoryWorkOrderRepository) UpdateWithVersion(_ context.Context, organizationID string, wo domain.WorkOrder, expectedVersion int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	orgOrders := r.byOrg[organizationID]
	if orgOrders == nil {
		return domain.ErrWorkOrderNotFound
	}
	existing, ok := orgOrders[wo.ID]
	if !ok {
		return domain.ErrWorkOrderNotFound
	}
	if existing.Version != expectedVersion {
		return domain.ErrVersionConflict
	}
	orgOrders[wo.ID] = cloneWorkOrder(wo)
	return nil
}

// List filters and paginates work orders strictly within organizationID.
func (r *InMemoryWorkOrderRepository) List(_ context.Context, organizationID string, filter WorkOrderListFilter) (WorkOrderListResult, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	limit := normalizeLimit(filter.Limit)
	orgOrders := r.byOrg[organizationID]
	if len(orgOrders) == 0 {
		return WorkOrderListResult{Items: []domain.WorkOrder{}}, nil
	}

	q := strings.ToLower(strings.TrimSpace(filter.Query))
	matched := make([]domain.WorkOrder, 0, len(orgOrders))
	for _, wo := range orgOrders {
		if filter.Status != "" && wo.Status != filter.Status {
			continue
		}
		if filter.PaymentStatus != "" && wo.PaymentStatus != filter.PaymentStatus {
			continue
		}
		if filter.CustomerID != "" && wo.CustomerID != filter.CustomerID {
			continue
		}
		if filter.CategoryID != "" && wo.CategoryID != filter.CategoryID {
			continue
		}
		if filter.AssignedTechnicianID != "" && wo.AssignedTechnicianID != filter.AssignedTechnicianID {
			continue
		}
		if q != "" {
			if !strings.Contains(strings.ToLower(wo.ReferenceID), q) &&
				!strings.Contains(strings.ToLower(wo.ItemName), q) &&
				!strings.Contains(strings.ToLower(wo.Brand), q) &&
				!strings.Contains(strings.ToLower(wo.Model), q) &&
				!strings.Contains(strings.ToLower(wo.SerialNumber), q) &&
				!strings.Contains(strings.ToLower(wo.ReportedIssue), q) {
				continue
			}
		}
		matched = append(matched, cloneWorkOrder(wo))
	}

	sort.Slice(matched, func(i, j int) bool {
		if !matched[i].CreatedAt.Equal(matched[j].CreatedAt) {
			return matched[i].CreatedAt.After(matched[j].CreatedAt)
		}
		return matched[i].ID < matched[j].ID
	})

	start := 0
	if cursor := strings.TrimSpace(filter.Cursor); cursor != "" {
		found := false
		for i, wo := range matched {
			if wo.ID == cursor {
				start = i + 1
				found = true
				break
			}
		}
		if !found {
			return WorkOrderListResult{Items: []domain.WorkOrder{}}, nil
		}
	}
	if start >= len(matched) {
		return WorkOrderListResult{Items: []domain.WorkOrder{}}, nil
	}

	end := start + limit
	hasMore := false
	if end < len(matched) {
		hasMore = true
	} else {
		end = len(matched)
	}

	pageItems := matched[start:end]
	var nextCursor string
	if hasMore && len(pageItems) > 0 {
		nextCursor = pageItems[len(pageItems)-1].ID
	}

	return WorkOrderListResult{
		Items:      pageItems,
		NextCursor: nextCursor,
		HasMore:    hasMore,
	}, nil
}

func (r *InMemoryWorkOrderRepository) GetCreateIdempotency(_ context.Context, organizationID, key string) (*domain.WorkOrder, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgKeys := r.createIdem[organizationID]
	if orgKeys == nil {
		return nil, nil
	}
	id, ok := orgKeys[key]
	if !ok {
		return nil, nil
	}
	wo, ok := r.byOrg[organizationID][id]
	if !ok {
		return nil, nil
	}
	cp := cloneWorkOrder(wo)
	return &cp, nil
}

func (r *InMemoryWorkOrderRepository) SaveCreateIdempotency(_ context.Context, organizationID, key, workOrderID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.createIdem[organizationID] == nil {
		r.createIdem[organizationID] = make(map[string]string)
	}
	r.createIdem[organizationID][key] = workOrderID
	return nil
}

func (r *InMemoryWorkOrderRepository) GetTransitionIdempotency(_ context.Context, organizationID, workOrderID, key string) (*domain.WorkOrder, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgKeys := r.transactIdem[organizationID]
	if orgKeys == nil {
		return nil, nil
	}
	snapshot, ok := orgKeys[workOrderID+"|"+key]
	if !ok {
		return nil, nil
	}
	cp := cloneWorkOrder(snapshot)
	return &cp, nil
}

func (r *InMemoryWorkOrderRepository) SaveTransitionIdempotency(_ context.Context, organizationID, workOrderID, key string, snapshot domain.WorkOrder) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.transactIdem[organizationID] == nil {
		r.transactIdem[organizationID] = make(map[string]domain.WorkOrder)
	}
	r.transactIdem[organizationID][workOrderID+"|"+key] = cloneWorkOrder(snapshot)
	return nil
}

func normalizeLimit(limit int) int {
	if limit <= 0 {
		return 25
	}
	if limit > 100 {
		return 100
	}
	return limit
}

func cloneServiceCategory(c domain.ServiceCategory) domain.ServiceCategory {
	cp := c
	if c.CustomFieldsSchema != nil {
		cp.CustomFieldsSchema = make(map[string]any, len(c.CustomFieldsSchema))
		for k, v := range c.CustomFieldsSchema {
			cp.CustomFieldsSchema[k] = v
		}
	}
	return cp
}

func cloneWorkOrder(wo domain.WorkOrder) domain.WorkOrder {
	cp := wo
	if wo.CustomFields != nil {
		cp.CustomFields = make(map[string]any, len(wo.CustomFields))
		for k, v := range wo.CustomFields {
			cp.CustomFields[k] = v
		}
	}
	if wo.History != nil {
		cp.History = make([]domain.TransitionRecord, len(wo.History))
		for i, h := range wo.History {
			hc := h
			if h.FromStatus != nil {
				st := *h.FromStatus
				hc.FromStatus = &st
			}
			cp.History[i] = hc
		}
	}
	return cp
}
