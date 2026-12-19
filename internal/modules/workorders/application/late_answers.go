package application

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
)

// Late answers: a customer answered a price and later tapped the other answer. The first answer
// stands, because work may have started, but staff are told so they can call.

// ErrLateAnswerNotFound means there is no open late answer for the order.
var ErrLateAnswerNotFound = errors.New("no open late answer for this order")

// LateAnswer is a customer's second, different answer to a price.
type LateAnswer struct {
	WorkOrderID   string
	ReferenceID   string
	ItemName      string
	CustomerName  string
	CustomerPhone string
	Answer        domain.QuotationDecision
	AmountMinor   int64
	Currency      string
	AnsweredAt    time.Time
}

// LateAnswerStore persists late answers in the shop's tenant schema.
type LateAnswerStore interface {
	// RecordLateAnswer opens an alert and reports whether it is new. Repeating the same answer
	// while one is open, or redelivering the same tap, changes nothing.
	RecordLateAnswer(ctx context.Context, organizationID, workOrderID, quotationID string, answer domain.QuotationDecision, sourceKey string, at time.Time) (bool, error)
	// ListOpenLateAnswers returns open alerts that still matter, newest first.
	ListOpenLateAnswers(ctx context.Context, organizationID string) ([]LateAnswer, error)
	// ResolveLateAnswer closes the open alert; ErrLateAnswerNotFound if none is open.
	ResolveLateAnswer(ctx context.Context, organizationID, workOrderID, actorUserID string, at time.Time) error
}

// WithLateAnswerStore enables alerts for customers who change their mind about a price.
func WithLateAnswerStore(store LateAnswerStore) Option {
	return func(s *Service) {
		if store != nil {
			s.lateAnswers = store
		}
	}
}

// AlreadyAnsweredError tells the customer-facing channels which answer stands.
// It unwraps to domain.ErrQuotationNotDecidable.
type AlreadyAnsweredError struct {
	Earlier domain.QuotationDecision
	// StaffTold is true when this tap was the other answer and staff now see an alert.
	StaffTold bool
}

func (e *AlreadyAnsweredError) Error() string {
	return fmt.Sprintf("%s: already %s", domain.ErrQuotationNotDecidable, e.Earlier)
}

func (e *AlreadyAnsweredError) Unwrap() error { return domain.ErrQuotationNotDecidable }

func fromCustomer(actor domain.ActorType) bool {
	return actor == domain.ActorTypeCustomerWhatsApp || actor == domain.ActorTypeCustomerPortal
}

// lateAnswer handles a customer's answer to a price that was already answered. It returns nil when
// the price is no longer the one that counts, so the caller gives the normal refusal.
func (s *Service) lateAnswer(ctx context.Context, orgID string, q domain.Quotation, now domain.QuotationDecision, sourceKey string) (*pendingAlert, error) {
	if s.lateAnswers == nil {
		return nil, nil
	}
	var earlier domain.QuotationDecision
	switch q.Status {
	case domain.QuotationStatusApproved:
		earlier = domain.QuotationDecisionApproved
	case domain.QuotationStatusRejected:
		earlier = domain.QuotationDecisionRejected
		all, err := s.quotations.ListByWorkOrder(ctx, orgID, q.WorkOrderID)
		if err != nil {
			return nil, err
		}
		for _, other := range all {
			if other.Version > q.Version {
				return nil, nil
			}
		}
	default:
		return nil, nil
	}
	wo, err := s.workOrders.GetByID(ctx, orgID, q.WorkOrderID)
	if err != nil {
		return nil, err
	}
	if wo == nil {
		return nil, nil
	}
	switch wo.Status {
	case domain.StatusDelivered, domain.StatusClosed, domain.StatusCancelled, domain.StatusReturnPending, domain.StatusServiceNotPossible:
		return nil, nil
	}
	if now == earlier {
		// Back to the answer that stands: nothing left to call about.
		if err := s.lateAnswers.ResolveLateAnswer(ctx, orgID, wo.ID, "", s.now().UTC()); err != nil && !errors.Is(err, ErrLateAnswerNotFound) {
			return nil, err
		}
		return nil, &AlreadyAnsweredError{Earlier: earlier}
	}
	created, err := s.lateAnswers.RecordLateAnswer(ctx, orgID, wo.ID, q.ID, now, sourceKey, s.now().UTC())
	if err != nil {
		return nil, err
	}
	var alert *pendingAlert
	if created {
		kind := StaffAlertWantsToDecline
		if now == domain.QuotationDecisionApproved {
			kind = StaffAlertWantsToApprove
		}
		alert = &pendingAlert{kind, *wo, q.TotalMinor, q.CurrencyCode}
	}
	return alert, &AlreadyAnsweredError{Earlier: earlier, StaffTold: true}
}

// ListLateAnswers returns customers who changed their mind about a price.
func (s *Service) ListLateAnswers(ctx context.Context, organizationID string) ([]LateAnswer, error) {
	if s.lateAnswers == nil {
		return nil, nil
	}
	return s.lateAnswers.ListOpenLateAnswers(ctx, organizationID)
}

// ResolveLateAnswer closes the alert after staff talked to the customer.
func (s *Service) ResolveLateAnswer(ctx context.Context, organizationID, workOrderID, actorUserID string) error {
	if s.lateAnswers == nil {
		return ErrLateAnswerNotFound
	}
	return s.lateAnswers.ResolveLateAnswer(ctx, organizationID, workOrderID, actorUserID, s.now().UTC())
}

// Staff alerts: something a customer did that staff should know about right away.

// StaffAlertKind says what the customer did.
type StaffAlertKind string

const (
	StaffAlertPriceApproved   StaffAlertKind = "PRICE_APPROVED"
	StaffAlertPriceDeclined   StaffAlertKind = "PRICE_DECLINED"
	StaffAlertWantsToDecline  StaffAlertKind = "WANTS_TO_DECLINE"
	StaffAlertWantsToApprove  StaffAlertKind = "WANTS_TO_APPROVE"
	StaffAlertCancelRequested StaffAlertKind = "CANCEL_REQUESTED"
)

// StaffAlert carries no customer name or phone: it appears on locked phones.
type StaffAlert struct {
	Kind        StaffAlertKind
	WorkOrderID string
	ReferenceID string
	ItemName    string
	AmountMinor int64
	Currency    string
}

// StaffNotifier sends alerts to staff devices. It must return at once and never fail the operation.
type StaffNotifier interface {
	NotifyStaff(ctx context.Context, organizationID string, alert StaffAlert)
}

// SetStaffNotifier wires phone alerts after construction.
func (s *Service) SetStaffNotifier(n StaffNotifier) {
	if n != nil {
		s.staff = n
	}
}

func (s *Service) alertStaff(ctx context.Context, orgID string, kind StaffAlertKind, wo domain.WorkOrder, amountMinor int64, currency string) {
	if s.staff == nil {
		return
	}
	s.staff.NotifyStaff(context.WithoutCancel(ctx), orgID, StaffAlert{
		Kind: kind, WorkOrderID: wo.ID, ReferenceID: wo.ReferenceID, ItemName: wo.ItemName,
		AmountMinor: amountMinor, Currency: currency,
	})
}
