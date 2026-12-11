package application

import (
	"context"
	"sync"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/tracking/domain"
)

// TrackingRepository defines persistence for hashed tracking tokens and manual WhatsApp share audit logs.
type TrackingRepository interface {
	SaveToken(ctx context.Context, token domain.TrackingToken) error
	GetByTokenHash(ctx context.Context, tokenHash string) (*domain.TrackingToken, error)
	RevokeActiveForWorkOrder(ctx context.Context, organizationID, workOrderID string, revokedAt time.Time) error
	LogManualShare(ctx context.Context, entry domain.ManualShareLog) error
	ListManualShares(ctx context.Context, organizationID, workOrderID string) ([]domain.ManualShareLog, error)
}

// InMemoryTrackingRepository is a thread-safe in-memory TrackingRepository.
type InMemoryTrackingRepository struct {
	mu           sync.RWMutex
	byHash       map[string]domain.TrackingToken
	activeByWO   map[string]string // "orgID|woID" -> tokenHash
	manualShares map[string][]domain.ManualShareLog
}

// NewInMemoryTrackingRepository constructs an empty TrackingRepository.
func NewInMemoryTrackingRepository() *InMemoryTrackingRepository {
	return &InMemoryTrackingRepository{
		byHash:       make(map[string]domain.TrackingToken),
		activeByWO:   make(map[string]string),
		manualShares: make(map[string][]domain.ManualShareLog),
	}
}

func (r *InMemoryTrackingRepository) SaveToken(_ context.Context, token domain.TrackingToken) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.byHash[token.TokenHash] = cloneToken(token)
	r.activeByWO[token.OrganizationID+"|"+token.WorkOrderID] = token.TokenHash
	return nil
}

func (r *InMemoryTrackingRepository) GetByTokenHash(_ context.Context, tokenHash string) (*domain.TrackingToken, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	tok, ok := r.byHash[tokenHash]
	if !ok {
		return nil, nil
	}
	cp := cloneToken(tok)
	return &cp, nil
}

func (r *InMemoryTrackingRepository) RevokeActiveForWorkOrder(_ context.Context, organizationID, workOrderID string, revokedAt time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := organizationID + "|" + workOrderID
	hash, ok := r.activeByWO[key]
	if !ok {
		return nil
	}
	if tok, exists := r.byHash[hash]; exists {
		t := revokedAt.UTC()
		tok.RevokedAt = &t
		r.byHash[hash] = tok
	}
	delete(r.activeByWO, key)
	return nil
}

func (r *InMemoryTrackingRepository) LogManualShare(_ context.Context, entry domain.ManualShareLog) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	key := entry.OrganizationID + "|" + entry.WorkOrderID
	r.manualShares[key] = append(r.manualShares[key], entry)
	return nil
}

func (r *InMemoryTrackingRepository) ListManualShares(_ context.Context, organizationID, workOrderID string) ([]domain.ManualShareLog, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	list := r.manualShares[organizationID+"|"+workOrderID]
	out := make([]domain.ManualShareLog, len(list))
	copy(out, list)
	return out, nil
}

func cloneToken(t domain.TrackingToken) domain.TrackingToken {
	cp := t
	if t.RevokedAt != nil {
		v := *t.RevokedAt
		cp.RevokedAt = &v
	}
	return cp
}
