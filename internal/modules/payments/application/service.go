package application

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/payments/domain"
)

// EntitlementsChecker verifies whether an organization's subscription permits write operations.
type EntitlementsChecker interface {
	CheckWriteAllowed(ctx context.Context, organizationID string) error
}

// WorkOrderPaymentTarget contains the work order financial metadata needed to validate and settle a payment.
type WorkOrderPaymentTarget struct {
	WorkOrderID       string
	CurrencyCode      string
	AgreedAmountMinor int64
}

// WorkOrderPaymentPort reads work order financial targets and updates payment totals independently of operational status.
type WorkOrderPaymentPort interface {
	GetWorkOrderPaymentTarget(ctx context.Context, organizationID, workOrderID string) (*WorkOrderPaymentTarget, error)
	UpdateWorkOrderPaymentTotals(ctx context.Context, organizationID, workOrderID string, totalPaidMinor int64, paymentStatus domain.PaymentStatus) error
}

// orderLocker is implemented by ports that can keep an order unchanged while a payment is recorded,
// and save the payment and the order's payment status together.
type orderLocker interface {
	InOrderTx(ctx context.Context, organizationID, workOrderID string, fn func(ctx context.Context) error) error
}

// RecordPaymentInput carries fields for recording a full or partial customer payment.
type RecordPaymentInput struct {
	AmountMinor    int64
	CurrencyCode   string
	Method         domain.PaymentMethod
	Reference      string
	Notes          string
	PaidAt         *time.Time
	ActorUserID    string
	ActorName      string
	IdempotencyKey string
}

// Option configures optional collaborators on payments.Service.
type Option func(*Service)

// WithEntitlementsChecker wires subscription write-entitlement enforcement.
func WithEntitlementsChecker(c EntitlementsChecker) Option {
	return func(s *Service) {
		if c != nil {
			s.entitlements = c
		}
	}
}

// WithWorkOrderPort wires cross-module work order financial verification and status reconciliation.
func WithWorkOrderPort(p WorkOrderPaymentPort) Option {
	return func(s *Service) {
		if p != nil {
			s.workOrders = p
		}
	}
}

// WithClock overrides the clock function for deterministic testing.
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		if now != nil {
			s.now = now
		}
	}
}

// Service orchestrates idempotent customer payment recording and work order payment status reconciliation.
type Service struct {
	mu           sync.Mutex
	repo         PaymentRepository
	workOrders   WorkOrderPaymentPort
	entitlements EntitlementsChecker
	now          func() time.Time
}

// NewService constructs a payments application service.
func NewService(repo PaymentRepository, opts ...Option) *Service {
	if repo == nil {
		repo = NewInMemoryPaymentRepository()
	}
	s := &Service{
		repo: repo,
		now:  func() time.Time { return time.Now().UTC() },
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// RecordPayment records a manual customer payment idempotently and recalculates work order payment status.
// Replaying the same Idempotency-Key returns the existing Payment without duplicating or double-counting.
func (s *Service) RecordPayment(ctx context.Context, organizationID, workOrderID string, in RecordPaymentInput) (domain.Payment, error) {
	orgID := strings.TrimSpace(organizationID)
	woID := strings.TrimSpace(workOrderID)
	if orgID == "" || woID == "" {
		return domain.Payment{}, domain.ErrWorkOrderNotFound
	}

	idemKey := strings.TrimSpace(in.IdempotencyKey)
	if idemKey == "" {
		return domain.Payment{}, domain.ErrMissingIdempotencyKey
	}

	if s.entitlements != nil {
		if err := s.entitlements.CheckWriteAllowed(ctx, orgID); err != nil {
			return domain.Payment{}, err
		}
	}

	// Check, insert and new total belong together: otherwise staff could be told that a payment
	// failed although it was stored, and record it a second time.
	if locker, ok := s.workOrders.(orderLocker); ok {
		var payment domain.Payment
		err := locker.InOrderTx(ctx, orgID, woID, func(ctx context.Context) error {
			var err error
			payment, err = s.recordPayment(ctx, orgID, woID, idemKey, in)
			return err
		})
		if err != nil {
			return domain.Payment{}, err
		}
		return payment, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recordPayment(ctx, orgID, woID, idemKey, in)
}

func (s *Service) recordPayment(ctx context.Context, orgID, woID, idemKey string, in RecordPaymentInput) (domain.Payment, error) {
	existing, err := s.repo.GetByIdempotencyKey(ctx, orgID, woID, idemKey)
	if err != nil {
		return domain.Payment{}, err
	}
	if existing != nil {
		if existing.AmountMinor != in.AmountMinor || existing.Method != in.Method {
			return domain.Payment{}, domain.ErrIdempotencyKeyReused
		}
		return *existing, nil
	}

	var target *WorkOrderPaymentTarget
	if s.workOrders != nil {
		target, err = s.workOrders.GetWorkOrderPaymentTarget(ctx, orgID, woID)
		if err != nil {
			return domain.Payment{}, err
		}
		if target == nil {
			return domain.Payment{}, domain.ErrWorkOrderNotFound
		}
	}

	currency := strings.ToUpper(strings.TrimSpace(in.CurrencyCode))
	if currency == "" && target != nil {
		currency = target.CurrencyCode
	}
	if target != nil && target.CurrencyCode != "" && currency != target.CurrencyCode {
		return domain.Payment{}, fmt.Errorf("%w: got %q, want %q", domain.ErrCurrencyMismatch, currency, target.CurrencyCode)
	}

	id, err := newUUIDv4()
	if err != nil {
		return domain.Payment{}, err
	}
	now := s.now().UTC()
	paidAt := now
	if in.PaidAt != nil {
		paidAt = in.PaidAt.UTC()
	}

	payment := domain.Payment{
		ID:             id,
		WorkOrderID:    woID,
		OrganizationID: orgID,
		AmountMinor:    in.AmountMinor,
		CurrencyCode:   currency,
		Method:         in.Method,
		Reference:      strings.TrimSpace(in.Reference),
		Notes:          strings.TrimSpace(in.Notes),
		IdempotencyKey: idemKey,
		RecordedBy:     strings.TrimSpace(in.ActorUserID),
		RecordedByName: strings.TrimSpace(in.ActorName),
		PaidAt:         paidAt,
		RecordedAt:     now,
	}
	if err := payment.Validate(); err != nil {
		return domain.Payment{}, err
	}

	if err := s.repo.Create(ctx, orgID, payment); err != nil {
		return domain.Payment{}, err
	}

	if s.workOrders != nil && target != nil {
		allPayments, err := s.repo.ListByWorkOrder(ctx, orgID, woID)
		if err != nil {
			return domain.Payment{}, err
		}
		var totalPaid int64
		for _, p := range allPayments {
			totalPaid += p.AmountMinor
		}
		status := domain.CalculatePaymentStatus(target.AgreedAmountMinor, totalPaid)
		if err := s.workOrders.UpdateWorkOrderPaymentTotals(ctx, orgID, woID, totalPaid, status); err != nil {
			return domain.Payment{}, err
		}
	}

	return payment, nil
}

// ListPaymentsByWorkOrder returns all recorded payments for a work order strictly scoped to organizationID.
func (s *Service) ListPaymentsByWorkOrder(ctx context.Context, organizationID, workOrderID string) ([]domain.Payment, error) {
	orgID := strings.TrimSpace(organizationID)
	woID := strings.TrimSpace(workOrderID)
	if orgID == "" || woID == "" {
		return []domain.Payment{}, nil
	}
	return s.repo.ListByWorkOrder(ctx, orgID, woID)
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate uuid: %w", err)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
