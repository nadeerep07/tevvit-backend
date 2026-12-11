package application

import (
	"context"
	"errors"
	"testing"

	"github.com/tevvit/tevvit-backend/internal/modules/payments/domain"
)

type stubWorkOrderPort struct {
	targets map[string]*WorkOrderPaymentTarget
	paid    map[string]int64
	status  map[string]domain.PaymentStatus
}

func (s *stubWorkOrderPort) GetWorkOrderPaymentTarget(_ context.Context, orgID, woID string) (*WorkOrderPaymentTarget, error) {
	t, ok := s.targets[orgID+"|"+woID]
	if !ok {
		return nil, domain.ErrWorkOrderNotFound
	}
	return t, nil
}

func (s *stubWorkOrderPort) UpdateWorkOrderPaymentTotals(_ context.Context, orgID, woID string, totalPaidMinor int64, st domain.PaymentStatus) error {
	s.paid[orgID+"|"+woID] = totalPaidMinor
	s.status[orgID+"|"+woID] = st
	return nil
}

func TestRecordPaymentIdempotencyAndStatusProgression(t *testing.T) {
	ctx := context.Background()
	port := &stubWorkOrderPort{
		targets: map[string]*WorkOrderPaymentTarget{
			"org-a|wo-1": {WorkOrderID: "wo-1", CurrencyCode: "AED", AgreedAmountMinor: 42000},
		},
		paid:   make(map[string]int64),
		status: make(map[string]domain.PaymentStatus),
	}
	svc := NewService(NewInMemoryPaymentRepository(), WithWorkOrderPort(port))

	// 1. Missing Idempotency-Key must fail
	if _, err := svc.RecordPayment(ctx, "org-a", "wo-1", RecordPaymentInput{
		AmountMinor: 20000, Method: domain.PaymentMethodCash,
	}); !errors.Is(err, domain.ErrMissingIdempotencyKey) {
		t.Fatalf("expected ErrMissingIdempotencyKey, got %v", err)
	}

	// 2. Partial payment (200.00 AED)
	p1, err := svc.RecordPayment(ctx, "org-a", "wo-1", RecordPaymentInput{
		AmountMinor:    20000,
		CurrencyCode:   "AED",
		Method:         domain.PaymentMethodCash,
		IdempotencyKey: "pay-key-1",
		ActorUserID:    "user-1",
	})
	if err != nil {
		t.Fatalf("RecordPayment partial error: %v", err)
	}
	if port.paid["org-a|wo-1"] != 20000 || port.status["org-a|wo-1"] != domain.PaymentStatusPartiallyPaid {
		t.Fatalf("got paid=%d status=%q, want 20000 PARTIALLY_PAID", port.paid["org-a|wo-1"], port.status["org-a|wo-1"])
	}

	// 3. Replay same Idempotency-Key MUST return same payment and NOT double-count
	p1Replay, err := svc.RecordPayment(ctx, "org-a", "wo-1", RecordPaymentInput{
		AmountMinor:    20000,
		CurrencyCode:   "AED",
		Method:         domain.PaymentMethodCash,
		IdempotencyKey: "pay-key-1",
		ActorUserID:    "user-1",
	})
	if err != nil {
		t.Fatalf("RecordPayment replay error: %v", err)
	}
	if p1Replay.ID != p1.ID {
		t.Fatalf("replay ID = %q, want %q", p1Replay.ID, p1.ID)
	}
	if port.paid["org-a|wo-1"] != 20000 {
		t.Fatalf("replay double-counted! paid = %d, want 20000", port.paid["org-a|wo-1"])
	}

	// 4. Final payment (220.00 AED) transitions status to PAID
	if _, err := svc.RecordPayment(ctx, "org-a", "wo-1", RecordPaymentInput{
		AmountMinor:    22000,
		CurrencyCode:   "AED",
		Method:         domain.PaymentMethodCard,
		IdempotencyKey: "pay-key-2",
		ActorUserID:    "user-1",
	}); err != nil {
		t.Fatalf("RecordPayment final error: %v", err)
	}
	if port.paid["org-a|wo-1"] != 42000 || port.status["org-a|wo-1"] != domain.PaymentStatusPaid {
		t.Fatalf("got paid=%d status=%q, want 42000 PAID", port.paid["org-a|wo-1"], port.status["org-a|wo-1"])
	}

	// 5. Cross-tenant payment rejected with ErrWorkOrderNotFound
	if _, err := svc.RecordPayment(ctx, "org-b", "wo-1", RecordPaymentInput{
		AmountMinor:    1000,
		Method:         domain.PaymentMethodCash,
		IdempotencyKey: "pay-cross-tenant",
	}); !errors.Is(err, domain.ErrWorkOrderNotFound) {
		t.Fatalf("expected ErrWorkOrderNotFound for cross-tenant payment, got %v", err)
	}
}
