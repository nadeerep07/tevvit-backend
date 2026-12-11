package application

import (
	"context"
	"sync"

	"github.com/tevvit/tevvit-backend/internal/modules/payments/domain"
)

// PaymentRepository defines tenant-scoped persistence and idempotency storage for payments.
type PaymentRepository interface {
	Create(ctx context.Context, organizationID string, p domain.Payment) error
	GetByIdempotencyKey(ctx context.Context, organizationID, workOrderID, key string) (*domain.Payment, error)
	ListByWorkOrder(ctx context.Context, organizationID, workOrderID string) ([]domain.Payment, error)
}

// InMemoryPaymentRepository is a thread-safe, strictly tenant-keyed in-memory PaymentRepository.
type InMemoryPaymentRepository struct {
	mu      sync.RWMutex
	byOrgWO map[string]map[string][]domain.Payment
	byIdem  map[string]map[string]domain.Payment
}

// NewInMemoryPaymentRepository constructs an empty tenant-isolated PaymentRepository.
func NewInMemoryPaymentRepository() *InMemoryPaymentRepository {
	return &InMemoryPaymentRepository{
		byOrgWO: make(map[string]map[string][]domain.Payment),
		byIdem:  make(map[string]map[string]domain.Payment),
	}
}

func (r *InMemoryPaymentRepository) Create(_ context.Context, organizationID string, p domain.Payment) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.byOrgWO[organizationID] == nil {
		r.byOrgWO[organizationID] = make(map[string][]domain.Payment)
	}
	if r.byIdem[organizationID] == nil {
		r.byIdem[organizationID] = make(map[string]domain.Payment)
	}
	idemComposite := p.WorkOrderID + "|" + p.IdempotencyKey
	if _, exists := r.byIdem[organizationID][idemComposite]; exists {
		return nil
	}
	r.byOrgWO[organizationID][p.WorkOrderID] = append(r.byOrgWO[organizationID][p.WorkOrderID], p)
	r.byIdem[organizationID][idemComposite] = p
	return nil
}

func (r *InMemoryPaymentRepository) GetByIdempotencyKey(_ context.Context, organizationID, workOrderID, key string) (*domain.Payment, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgKeys := r.byIdem[organizationID]
	if orgKeys == nil {
		return nil, nil
	}
	p, ok := orgKeys[workOrderID+"|"+key]
	if !ok {
		return nil, nil
	}
	cp := p
	return &cp, nil
}

func (r *InMemoryPaymentRepository) ListByWorkOrder(_ context.Context, organizationID, workOrderID string) ([]domain.Payment, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	orgMap := r.byOrgWO[organizationID]
	if orgMap == nil {
		return []domain.Payment{}, nil
	}
	list := orgMap[workOrderID]
	out := make([]domain.Payment, len(list))
	copy(out, list)
	return out, nil
}
