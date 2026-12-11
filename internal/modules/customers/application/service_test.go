package application

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/customers/domain"
)

type stubEntitlements struct {
	err error
}

func (s stubEntitlements) CheckWriteAllowed(_ context.Context, _ string) error {
	return s.err
}

func TestCustomerService_CRUDAndSearchPagination(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	tick := 0
	svc := NewService(NewInMemoryCustomerRepository(), WithClock(func() time.Time {
		tick++
		return base.Add(time.Duration(tick) * time.Minute)
	}))

	c1, err := svc.CreateCustomer(ctx, "org-a", CreateCustomerInput{
		FullName:        "Ahmed Al Mansoori",
		PhoneE164:       "+971501111111",
		Email:           "ahmed@example.ae",
		WhatsAppConsent: true,
		IdempotencyKey:  "idem-1",
	})
	if err != nil {
		t.Fatalf("CreateCustomer(c1) error = %v", err)
	}

	// Idempotent retry returns same customer ID
	c1Dup, err := svc.CreateCustomer(ctx, "org-a", CreateCustomerInput{
		FullName:       "Ahmed Al Mansoori",
		PhoneE164:      "+971501111111",
		IdempotencyKey: "idem-1",
	})
	if err != nil {
		t.Fatalf("CreateCustomer(idempotent) error = %v", err)
	}
	if c1Dup.ID != c1.ID {
		t.Fatalf("idempotent retry returned ID %s, want %s", c1Dup.ID, c1.ID)
	}

	// Duplicate phone without idempotency key returns ErrDuplicatePhone
	if _, err := svc.CreateCustomer(ctx, "org-a", CreateCustomerInput{
		FullName:  "Another Ahmed",
		PhoneE164: "+971501111111",
	}); !errors.Is(err, domain.ErrDuplicatePhone) {
		t.Fatalf("expected ErrDuplicatePhone, got %v", err)
	}

	c2, err := svc.CreateCustomer(ctx, "org-a", CreateCustomerInput{
		FullName:  "Sara Hassan",
		PhoneE164: "+971502222222",
		Email:     "sara@example.ae",
	})
	if err != nil {
		t.Fatalf("CreateCustomer(c2) error = %v", err)
	}

	_, err = svc.CreateCustomer(ctx, "org-a", CreateCustomerInput{
		FullName:  "Omar Khalid",
		PhoneE164: "+971503333333",
		Email:     "omar@example.ae",
	})
	if err != nil {
		t.Fatalf("CreateCustomer(c3) error = %v", err)
	}

	// Update customer
	newName := "Sara Al Hassan"
	consent := true
	updated, err := svc.UpdateCustomer(ctx, "org-a", c2.ID, UpdateCustomerInput{
		FullName:        &newName,
		WhatsAppConsent: &consent,
	})
	if err != nil {
		t.Fatalf("UpdateCustomer() error = %v", err)
	}
	if updated.FullName != newName || !updated.WhatsAppConsent {
		t.Fatalf("unexpected updated customer: %+v", updated)
	}

	// Search by query (email)
	res, err := svc.ListCustomers(ctx, "org-a", ListFilter{Query: "sara@example.ae"})
	if err != nil {
		t.Fatalf("ListCustomers(q) error = %v", err)
	}
	if len(res.Items) != 1 || res.Items[0].ID != c2.ID {
		t.Fatalf("expected 1 match for sara, got %+v", res.Items)
	}

	// Cursor pagination (limit 2 -> page 1 has 2 items + hasMore, page 2 has 1 item)
	p1, err := svc.ListCustomers(ctx, "org-a", ListFilter{Limit: 2})
	if err != nil {
		t.Fatalf("ListCustomers(p1) error = %v", err)
	}
	if len(p1.Items) != 2 || !p1.HasMore || p1.NextCursor == "" {
		t.Fatalf("unexpected page 1: len=%d hasMore=%v cursor=%q", len(p1.Items), p1.HasMore, p1.NextCursor)
	}

	p2, err := svc.ListCustomers(ctx, "org-a", ListFilter{Limit: 2, Cursor: p1.NextCursor})
	if err != nil {
		t.Fatalf("ListCustomers(p2) error = %v", err)
	}
	if len(p2.Items) != 1 || p2.HasMore {
		t.Fatalf("unexpected page 2: len=%d hasMore=%v", len(p2.Items), p2.HasMore)
	}
}

func TestCustomerService_CrossTenantIsolation(t *testing.T) {
	ctx := context.Background()
	svc := NewService(NewInMemoryCustomerRepository())

	custA, err := svc.CreateCustomer(ctx, "org-a", CreateCustomerInput{
		FullName:  "Tenant A Customer",
		PhoneE164: "+971509999999",
	})
	if err != nil {
		t.Fatalf("CreateCustomer(org-a) error = %v", err)
	}

	// Same phone number is allowed in Tenant B (separate tenant namespace)
	custB, err := svc.CreateCustomer(ctx, "org-b", CreateCustomerInput{
		FullName:  "Tenant B Customer",
		PhoneE164: "+971509999999",
	})
	if err != nil {
		t.Fatalf("CreateCustomer(org-b) error = %v", err)
	}

	// Tenant B cannot read Tenant A's customer
	if _, err := svc.GetCustomer(ctx, "org-b", custA.ID); !errors.Is(err, domain.ErrCustomerNotFound) {
		t.Fatalf("expected ErrCustomerNotFound for cross-tenant get, got %v", err)
	}

	// Tenant B cannot update Tenant A's customer
	hacked := "Hacked"
	if _, err := svc.UpdateCustomer(ctx, "org-b", custA.ID, UpdateCustomerInput{FullName: &hacked}); !errors.Is(err, domain.ErrCustomerNotFound) {
		t.Fatalf("expected ErrCustomerNotFound for cross-tenant update, got %v", err)
	}

	// Tenant B list only returns Tenant B's customer
	listB, err := svc.ListCustomers(ctx, "org-b", ListFilter{})
	if err != nil {
		t.Fatalf("ListCustomers(org-b) error = %v", err)
	}
	if len(listB.Items) != 1 || listB.Items[0].ID != custB.ID {
		t.Fatalf("cross-tenant leak detected: %+v", listB.Items)
	}
}

func TestCustomerService_EntitlementsReadOnlyBlocksWrites(t *testing.T) {
	ctx := context.Background()
	svc := NewService(
		NewInMemoryCustomerRepository(),
		WithEntitlementsChecker(stubEntitlements{err: domain.ErrSubscriptionReadOnly}),
	)

	if _, err := svc.CreateCustomer(ctx, "org-expired", CreateCustomerInput{
		FullName:  "Blocked Customer",
		PhoneE164: "+971501234567",
	}); !errors.Is(err, domain.ErrSubscriptionReadOnly) {
		t.Fatalf("expected ErrSubscriptionReadOnly, got %v", err)
	}
}
