package application

import (
	"context"

	"github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
)

// Customer-facing milestones that may produce a WhatsApp message.
const (
	EventWorkOrderReceived  = "WORK_ORDER_RECEIVED"
	EventQuotationReady     = "QUOTATION_READY"
	EventReadyForCollection = "READY_FOR_COLLECTION"
	EventDelivered          = "DELIVERED"
)

// WorkOrderEvent describes a customer-facing milestone of a work order.
type WorkOrderEvent struct {
	Event            string
	WorkOrderID      string
	ReferenceID      string
	CustomerID       string
	ItemName         string
	ActorUserID      string
	QuotationID      string
	QuotationVersion int
	QuoteTotalMinor  int64
	Currency         string
	// ExtraCharge is true when the customer had already agreed to a price for this order.
	ExtraCharge bool
	// WhatsAppMode is the work order's own choice: AUTO follows the shop settings,
	// MANUAL always waits for a person, DISABLED sends nothing for this order.
	WhatsAppMode string
}

// WorkOrderEventNotifier receives milestones after they are committed. It decides whether a
// customer message is created (shop settings, customer WhatsApp preference) and must never
// fail or slow down the work order operation itself.
type WorkOrderEventNotifier interface {
	NotifyWorkOrderEvent(ctx context.Context, organizationID string, ev WorkOrderEvent)
}

// WithEventNotifier wires customer message creation for work order milestones.
func WithEventNotifier(n WorkOrderEventNotifier) Option {
	return func(s *Service) {
		if n != nil {
			s.events = n
		}
	}
}

// SetEventNotifier wires the notifier after construction (it depends on services built later).
func (s *Service) SetEventNotifier(n WorkOrderEventNotifier) {
	if n != nil {
		s.events = n
	}
}

func (s *Service) emit(ctx context.Context, orgID string, ev WorkOrderEvent) {
	if s.events == nil {
		return
	}
	// Detached from request cancellation: the milestone is already committed.
	s.events.NotifyWorkOrderEvent(context.WithoutCancel(ctx), orgID, ev)
}

// emitStatusChange emits the milestone for a committed status change, if it has one.
func (s *Service) emitStatusChange(ctx context.Context, orgID string, prev domain.Status, wo domain.WorkOrder, actorUserID string) {
	if prev == wo.Status {
		return
	}
	var event string
	switch wo.Status {
	case domain.StatusReadyForCollection:
		event = EventReadyForCollection
	case domain.StatusDelivered:
		event = EventDelivered
	default:
		return
	}
	s.emit(ctx, orgID, WorkOrderEvent{
		Event: event, WorkOrderID: wo.ID, ReferenceID: wo.ReferenceID, CustomerID: wo.CustomerID,
		ItemName: wo.ItemName, ActorUserID: actorUserID, WhatsAppMode: string(wo.WhatsAppMode),
	})
}
