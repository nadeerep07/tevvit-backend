package application

import (
	"context"
	"errors"
)

// ErrDuplicateRequest means a request with the same Idempotency-Key finished first.
var ErrDuplicateRequest = errors.New("this request was already carried out")

// OrderTransactor is implemented by stores that can change an order and everything that belongs to
// it (prices, payments, handover) all together or not at all.
type OrderTransactor interface {
	// InOrderTx runs fn in one transaction. Store calls made with fn's context join it. The order is
	// locked until the end; an empty workOrderID locks nothing.
	InOrderTx(ctx context.Context, organizationID, workOrderID string, fn func(ctx context.Context) error) error
}

// InOrderTx runs fn as one unit for an order. Messages and alerts must be sent after it returns,
// with the caller's own context, so nobody is told about a change that was not saved.
func (s *Service) InOrderTx(ctx context.Context, organizationID, workOrderID string, fn func(ctx context.Context) error) error {
	if t, ok := s.workOrders.(OrderTransactor); ok {
		return t.InOrderTx(ctx, organizationID, workOrderID, fn)
	}
	return fn(ctx)
}
