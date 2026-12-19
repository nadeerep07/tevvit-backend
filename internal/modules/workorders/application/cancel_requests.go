package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
)

// Cancel requests: a customer tapped "Cancel booking" on WhatsApp. The order is not cancelled
// automatically (the item is still at the shop and work may be planned); staff confirm or keep it.

var (
	// ErrCancelRequestsUnavailable means the store is not wired.
	ErrCancelRequestsUnavailable = errors.New("cancel requests are not available")
	// ErrCancelRequestWrongSender means the tap came from a number that is not the customer's.
	ErrCancelRequestWrongSender = errors.New("cancel request sender does not match the customer")
	// ErrCancelNotPossible means work has progressed too far for the order to be cancelled.
	ErrCancelNotPossible = errors.New("this order can no longer be cancelled")
	// ErrCancelRequestNotFound means there is no open request for the order.
	ErrCancelRequestNotFound = errors.New("no open cancel request for this order")
)

// Cancel request resolutions.
const (
	CancelDecisionCancel = "CANCEL"
	CancelDecisionKeep   = "KEEP"
)

// CancelRequest is an open or resolved customer request to cancel an order.
type CancelRequest struct {
	WorkOrderID  string     `json:"work_order_id"`
	ReferenceID  string     `json:"reference_id"`
	ItemName     string     `json:"item_name"`
	CustomerName string     `json:"customer_name"`
	Status       string     `json:"work_order_status"`
	RequestedAt  time.Time  `json:"requested_at"`
	ResolvedAt   *time.Time `json:"resolved_at,omitempty"`
	Resolution   string     `json:"resolution,omitempty"`
}

// CancelRequestStore persists cancel requests in the shop's tenant schema.
type CancelRequestStore interface {
	// RecordCancelRequest opens a request; a repeat tap while one is open changes nothing.
	// It reports whether the request is new.
	RecordCancelRequest(ctx context.Context, organizationID, workOrderID, providerMessageID string, at time.Time) (bool, error)
	// ListOpenCancelRequests returns unresolved requests, newest first, with order details.
	ListOpenCancelRequests(ctx context.Context, organizationID string) ([]CancelRequest, error)
	// GetOpenCancelRequest returns the open request for an order, or nil.
	GetOpenCancelRequest(ctx context.Context, organizationID, workOrderID string) (*CancelRequest, error)
	// ResolveCancelRequest closes the open request; ErrCancelRequestNotFound if none is open.
	ResolveCancelRequest(ctx context.Context, organizationID, workOrderID, resolution, actorUserID string, at time.Time) error
}

// WithCancelRequestStore enables customer cancel requests.
func WithCancelRequestStore(store CancelRequestStore) Option {
	return func(s *Service) {
		if store != nil {
			s.cancelReqs = store
		}
	}
}

func cancellable(status domain.Status) bool {
	_, err := domain.NextStatus(status, domain.ActionCancel)
	return err == nil
}

// RequestCancellationFromCustomer records a "Cancel booking" tap after checking that it comes
// from the order's customer and that the order can still be cancelled.
func (s *Service) RequestCancellationFromCustomer(ctx context.Context, organizationID, workOrderID, senderE164, providerMessageID string) error {
	if s.cancelReqs == nil {
		return ErrCancelRequestsUnavailable
	}
	detail, err := s.GetWorkOrderDetail(ctx, organizationID, workOrderID)
	if err != nil {
		return err
	}
	if detail.Customer == nil || digitsOnly(detail.Customer.Phone) == "" ||
		digitsOnly(detail.Customer.Phone) != digitsOnly(senderE164) {
		return ErrCancelRequestWrongSender
	}
	if !cancellable(detail.WorkOrder.Status) {
		return ErrCancelNotPossible
	}
	created, err := s.cancelReqs.RecordCancelRequest(ctx, organizationID, workOrderID, providerMessageID, s.now().UTC())
	if err != nil {
		return err
	}
	if created {
		s.alertStaff(ctx, organizationID, StaffAlertCancelRequested, detail.WorkOrder, 0, "")
	}
	return nil
}

// ListCancelRequests returns open requests for orders that can still be cancelled.
func (s *Service) ListCancelRequests(ctx context.Context, organizationID string) ([]CancelRequest, error) {
	if s.cancelReqs == nil {
		return []CancelRequest{}, nil
	}
	items, err := s.cancelReqs.ListOpenCancelRequests(ctx, organizationID)
	if err != nil {
		return nil, err
	}
	out := make([]CancelRequest, 0, len(items))
	for _, it := range items {
		if cancellable(domain.Status(it.Status)) {
			out = append(out, it)
		}
	}
	return out, nil
}

// GetCancelRequest returns the open request for an order, or nil.
func (s *Service) GetCancelRequest(ctx context.Context, organizationID, workOrderID string) (*CancelRequest, error) {
	if s.cancelReqs == nil {
		return nil, nil
	}
	return s.cancelReqs.GetOpenCancelRequest(ctx, organizationID, workOrderID)
}

// ResolveCancelRequestInput is staff's decision on a customer's request.
type ResolveCancelRequestInput struct {
	Decision    string
	ActorUserID string
	ActorName   string
}

// ResolveCancelRequest cancels the order (CANCEL) or keeps it (KEEP) and closes the request.
func (s *Service) ResolveCancelRequest(ctx context.Context, organizationID, workOrderID string, in ResolveCancelRequestInput) (domain.WorkOrder, error) {
	if s.cancelReqs == nil {
		return domain.WorkOrder{}, ErrCancelRequestsUnavailable
	}
	open, err := s.cancelReqs.GetOpenCancelRequest(ctx, organizationID, workOrderID)
	if err != nil {
		return domain.WorkOrder{}, err
	}
	if open == nil {
		return domain.WorkOrder{}, ErrCancelRequestNotFound
	}
	detail, err := s.GetWorkOrderDetail(ctx, organizationID, workOrderID)
	if err != nil {
		return domain.WorkOrder{}, err
	}
	wo := detail.WorkOrder
	resolution := "KEPT"
	switch strings.ToUpper(strings.TrimSpace(in.Decision)) {
	case CancelDecisionCancel:
		if !cancellable(wo.Status) {
			return domain.WorkOrder{}, ErrCancelNotPossible
		}
		wo, err = s.ExecuteTransition(ctx, organizationID, workOrderID, TransitionInput{
			Action:          string(domain.ActionCancel),
			ExpectedVersion: wo.Version,
			Reason:          "Customer asked to cancel on WhatsApp",
			ActorUserID:     in.ActorUserID,
			ActorName:       in.ActorName,
			ActorType:       domain.ActorTypeStaff,
			IdempotencyKey:  fmt.Sprintf("cancel-request:%s:%d", workOrderID, open.RequestedAt.UnixNano()),
		})
		if err != nil {
			return domain.WorkOrder{}, err
		}
		resolution = "CANCELLED"
	case CancelDecisionKeep:
	default:
		return domain.WorkOrder{}, fmt.Errorf("%w: decision must be CANCEL or KEEP", domain.ErrInvalidWorkOrder)
	}
	if err := s.cancelReqs.ResolveCancelRequest(ctx, organizationID, workOrderID, resolution, in.ActorUserID, s.now().UTC()); err != nil {
		return domain.WorkOrder{}, err
	}
	return wo, nil
}

func digitsOnly(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
