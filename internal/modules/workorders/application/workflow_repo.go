package application

import (
	"context"
	"sort"
	"sync"

	"github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
)

// InspectionRepository defines tenant-scoped persistence for work order inspections.
type InspectionRepository interface {
	Create(ctx context.Context, organizationID string, ins domain.Inspection) error
	ListByWorkOrder(ctx context.Context, organizationID, workOrderID string) ([]domain.Inspection, error)
	GetIdempotency(ctx context.Context, organizationID, workOrderID, key string) (*domain.Inspection, error)
	SaveIdempotency(ctx context.Context, organizationID, workOrderID, key string, ins domain.Inspection) error
}

// InMemoryInspectionRepository is a thread-safe, strictly tenant-keyed in-memory InspectionRepository.
type InMemoryInspectionRepository struct {
	mu      sync.RWMutex
	byOrgWO map[string]map[string][]domain.Inspection
	idem    map[string]map[string]domain.Inspection
}

// NewInMemoryInspectionRepository constructs an empty tenant-isolated InspectionRepository.
func NewInMemoryInspectionRepository() *InMemoryInspectionRepository {
	return &InMemoryInspectionRepository{
		byOrgWO: make(map[string]map[string][]domain.Inspection),
		idem:    make(map[string]map[string]domain.Inspection),
	}
}

func (r *InMemoryInspectionRepository) Create(_ context.Context, organizationID string, ins domain.Inspection) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.byOrgWO[organizationID] == nil {
		r.byOrgWO[organizationID] = make(map[string][]domain.Inspection)
	}
	r.byOrgWO[organizationID][ins.WorkOrderID] = append(r.byOrgWO[organizationID][ins.WorkOrderID], cloneInspection(ins))
	return nil
}

func (r *InMemoryInspectionRepository) ListByWorkOrder(_ context.Context, organizationID, workOrderID string) ([]domain.Inspection, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgMap := r.byOrgWO[organizationID]
	if orgMap == nil {
		return []domain.Inspection{}, nil
	}
	list := orgMap[workOrderID]
	out := make([]domain.Inspection, len(list))
	for i, ins := range list {
		out[i] = cloneInspection(ins)
	}
	return out, nil
}

func (r *InMemoryInspectionRepository) GetIdempotency(_ context.Context, organizationID, workOrderID, key string) (*domain.Inspection, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgMap := r.idem[organizationID]
	if orgMap == nil {
		return nil, nil
	}
	ins, ok := orgMap[workOrderID+"|"+key]
	if !ok {
		return nil, nil
	}
	cp := cloneInspection(ins)
	return &cp, nil
}

func (r *InMemoryInspectionRepository) SaveIdempotency(_ context.Context, organizationID, workOrderID, key string, ins domain.Inspection) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.idem[organizationID] == nil {
		r.idem[organizationID] = make(map[string]domain.Inspection)
	}
	r.idem[organizationID][workOrderID+"|"+key] = cloneInspection(ins)
	return nil
}

// QuotationRepository defines tenant-scoped persistence for versioned quotations and decision records.
type QuotationRepository interface {
	Create(ctx context.Context, organizationID string, q domain.Quotation) error
	GetByID(ctx context.Context, organizationID, quotationID string) (*domain.Quotation, error)
	Update(ctx context.Context, organizationID string, q domain.Quotation) error
	ListByWorkOrder(ctx context.Context, organizationID, workOrderID string) ([]domain.Quotation, error)
	SupersedeOpenByWorkOrder(ctx context.Context, organizationID, workOrderID string) (nextVersion int, err error)
	GetCreateIdempotency(ctx context.Context, organizationID, workOrderID, key string) (*domain.Quotation, error)
	SaveCreateIdempotency(ctx context.Context, organizationID, workOrderID, key, quotationID string) error
	GetResponseIdempotency(ctx context.Context, organizationID, quotationID, key string) (*domain.QuotationResponseRecord, error)
	SaveResponseIdempotency(ctx context.Context, organizationID, quotationID, key string, rec domain.QuotationResponseRecord) error
}

// InMemoryQuotationRepository is a thread-safe, strictly tenant-keyed in-memory QuotationRepository.
type InMemoryQuotationRepository struct {
	mu           sync.RWMutex
	byOrg        map[string]map[string]domain.Quotation
	byOrgWO      map[string]map[string][]string
	createIdem   map[string]map[string]string
	responseIdem map[string]map[string]domain.QuotationResponseRecord
}

// NewInMemoryQuotationRepository constructs an empty tenant-isolated QuotationRepository.
func NewInMemoryQuotationRepository() *InMemoryQuotationRepository {
	return &InMemoryQuotationRepository{
		byOrg:        make(map[string]map[string]domain.Quotation),
		byOrgWO:      make(map[string]map[string][]string),
		createIdem:   make(map[string]map[string]string),
		responseIdem: make(map[string]map[string]domain.QuotationResponseRecord),
	}
}

func (r *InMemoryQuotationRepository) Create(_ context.Context, organizationID string, q domain.Quotation) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.byOrg[organizationID] == nil {
		r.byOrg[organizationID] = make(map[string]domain.Quotation)
	}
	if r.byOrgWO[organizationID] == nil {
		r.byOrgWO[organizationID] = make(map[string][]string)
	}
	r.byOrg[organizationID][q.ID] = cloneQuotation(q)
	r.byOrgWO[organizationID][q.WorkOrderID] = append(r.byOrgWO[organizationID][q.WorkOrderID], q.ID)
	return nil
}

func (r *InMemoryQuotationRepository) GetByID(_ context.Context, organizationID, quotationID string) (*domain.Quotation, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgMap := r.byOrg[organizationID]
	if orgMap == nil {
		return nil, nil
	}
	q, ok := orgMap[quotationID]
	if !ok {
		return nil, nil
	}
	cp := cloneQuotation(q)
	return &cp, nil
}

func (r *InMemoryQuotationRepository) Update(_ context.Context, organizationID string, q domain.Quotation) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	orgMap := r.byOrg[organizationID]
	if orgMap == nil {
		return domain.ErrQuotationNotFound
	}
	if _, ok := orgMap[q.ID]; !ok {
		return domain.ErrQuotationNotFound
	}
	orgMap[q.ID] = cloneQuotation(q)
	if q.Status == domain.QuotationStatusApproved {
		for id, other := range orgMap {
			if id != q.ID && other.WorkOrderID == q.WorkOrderID && other.Status == domain.QuotationStatusApproved {
				other.Status = domain.QuotationStatusSuperseded
				orgMap[id] = other
			}
		}
	}
	return nil
}

func (r *InMemoryQuotationRepository) ListByWorkOrder(_ context.Context, organizationID, workOrderID string) ([]domain.Quotation, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgWO := r.byOrgWO[organizationID]
	if orgWO == nil {
		return []domain.Quotation{}, nil
	}
	ids := orgWO[workOrderID]
	out := make([]domain.Quotation, 0, len(ids))
	for _, id := range ids {
		if q, ok := r.byOrg[organizationID][id]; ok {
			out = append(out, cloneQuotation(q))
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Version < out[j].Version
	})
	return out, nil
}

// SupersedeOpenByWorkOrder atomically marks all prior DRAFT/SENT quotations for the work order as SUPERSEDED
// and returns the next sequential version number.
func (r *InMemoryQuotationRepository) SupersedeOpenByWorkOrder(_ context.Context, organizationID, workOrderID string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	maxVer := 0
	if orgWO := r.byOrgWO[organizationID]; orgWO != nil {
		for _, id := range orgWO[workOrderID] {
			q, ok := r.byOrg[organizationID][id]
			if !ok {
				continue
			}
			if q.Version > maxVer {
				maxVer = q.Version
			}
			if q.Status == domain.QuotationStatusDraft || q.Status == domain.QuotationStatusSent {
				q.Status = domain.QuotationStatusSuperseded
				r.byOrg[organizationID][id] = q
			}
		}
	}
	return maxVer + 1, nil
}

func (r *InMemoryQuotationRepository) GetCreateIdempotency(_ context.Context, organizationID, workOrderID, key string) (*domain.Quotation, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgKeys := r.createIdem[organizationID]
	if orgKeys == nil {
		return nil, nil
	}
	qID, ok := orgKeys[workOrderID+"|"+key]
	if !ok {
		return nil, nil
	}
	q, ok := r.byOrg[organizationID][qID]
	if !ok {
		return nil, nil
	}
	cp := cloneQuotation(q)
	return &cp, nil
}

func (r *InMemoryQuotationRepository) SaveCreateIdempotency(_ context.Context, organizationID, workOrderID, key, quotationID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.createIdem[organizationID] == nil {
		r.createIdem[organizationID] = make(map[string]string)
	}
	r.createIdem[organizationID][workOrderID+"|"+key] = quotationID
	return nil
}

func (r *InMemoryQuotationRepository) GetResponseIdempotency(_ context.Context, organizationID, quotationID, key string) (*domain.QuotationResponseRecord, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgKeys := r.responseIdem[organizationID]
	if orgKeys == nil {
		return nil, nil
	}
	rec, ok := orgKeys[quotationID+"|"+key]
	if !ok {
		return nil, nil
	}
	cp := rec
	return &cp, nil
}

func (r *InMemoryQuotationRepository) SaveResponseIdempotency(_ context.Context, organizationID, quotationID, key string, rec domain.QuotationResponseRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.responseIdem[organizationID] == nil {
		r.responseIdem[organizationID] = make(map[string]domain.QuotationResponseRecord)
	}
	r.responseIdem[organizationID][quotationID+"|"+key] = rec
	return nil
}

// HandoverRepository defines tenant-scoped persistence for physical item handovers.
type HandoverRepository interface {
	Create(ctx context.Context, organizationID string, h domain.Handover) error
	GetByWorkOrder(ctx context.Context, organizationID, workOrderID string) (*domain.Handover, error)
	GetIdempotency(ctx context.Context, organizationID, workOrderID, key string) (*domain.Handover, error)
	SaveIdempotency(ctx context.Context, organizationID, workOrderID, key string, h domain.Handover) error
}

// InMemoryHandoverRepository is a thread-safe, strictly tenant-keyed in-memory HandoverRepository.
type InMemoryHandoverRepository struct {
	mu      sync.RWMutex
	byOrgWO map[string]map[string]domain.Handover
	idem    map[string]map[string]domain.Handover
}

// NewInMemoryHandoverRepository constructs an empty tenant-isolated HandoverRepository.
func NewInMemoryHandoverRepository() *InMemoryHandoverRepository {
	return &InMemoryHandoverRepository{
		byOrgWO: make(map[string]map[string]domain.Handover),
		idem:    make(map[string]map[string]domain.Handover),
	}
}

func (r *InMemoryHandoverRepository) Create(_ context.Context, organizationID string, h domain.Handover) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.byOrgWO[organizationID] == nil {
		r.byOrgWO[organizationID] = make(map[string]domain.Handover)
	}
	if _, exists := r.byOrgWO[organizationID][h.WorkOrderID]; exists {
		return domain.ErrHandoverAlreadyRecorded
	}
	r.byOrgWO[organizationID][h.WorkOrderID] = h
	return nil
}

func (r *InMemoryHandoverRepository) GetByWorkOrder(_ context.Context, organizationID, workOrderID string) (*domain.Handover, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgMap := r.byOrgWO[organizationID]
	if orgMap == nil {
		return nil, nil
	}
	h, ok := orgMap[workOrderID]
	if !ok {
		return nil, nil
	}
	cp := h
	return &cp, nil
}

func (r *InMemoryHandoverRepository) GetIdempotency(_ context.Context, organizationID, workOrderID, key string) (*domain.Handover, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgMap := r.idem[organizationID]
	if orgMap == nil {
		return nil, nil
	}
	h, ok := orgMap[workOrderID+"|"+key]
	if !ok {
		return nil, nil
	}
	cp := h
	return &cp, nil
}

func (r *InMemoryHandoverRepository) SaveIdempotency(_ context.Context, organizationID, workOrderID, key string, h domain.Handover) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.idem[organizationID] == nil {
		r.idem[organizationID] = make(map[string]domain.Handover)
	}
	r.idem[organizationID][workOrderID+"|"+key] = h
	return nil
}

func cloneInspection(ins domain.Inspection) domain.Inspection {
	cp := ins
	if ins.EstimatedCompletionAt != nil {
		t := *ins.EstimatedCompletionAt
		cp.EstimatedCompletionAt = &t
	}
	if ins.AttachmentAssetIDs != nil {
		cp.AttachmentAssetIDs = make([]string, len(ins.AttachmentAssetIDs))
		copy(cp.AttachmentAssetIDs, ins.AttachmentAssetIDs)
	}
	return cp
}

func cloneQuotation(q domain.Quotation) domain.Quotation {
	cp := q
	if q.ExpiresAt != nil {
		t := *q.ExpiresAt
		cp.ExpiresAt = &t
	}
	if q.DecidedAt != nil {
		t := *q.DecidedAt
		cp.DecidedAt = &t
	}
	if q.LineItems != nil {
		cp.LineItems = make([]domain.QuotationLineItem, len(q.LineItems))
		copy(cp.LineItems, q.LineItems)
	}
	return cp
}
