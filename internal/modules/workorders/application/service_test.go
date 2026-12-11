package application

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/modules/workorders/domain"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

type stubEntitlements struct {
	err error
}

func (s stubEntitlements) CheckWriteAllowed(_ context.Context, _ string) error {
	return s.err
}

type stubOrgConfig struct {
	prefix      string
	includeYear bool
	currency    string
}

func (s stubOrgConfig) GetReferenceConfig(_ context.Context, _ string) (ReferenceConfig, error) {
	return ReferenceConfig{
		Format: tenant.ReferenceFormat{
			Prefix:      s.prefix,
			Padding:     6,
			IncludeYear: s.includeYear,
		},
		CurrencyCode: s.currency,
	}, nil
}

func TestWorkOrderService_LifecycleIdempotencyAndConcurrency(t *testing.T) {
	ctx := context.Background()
	svc := NewService(
		NewInMemoryServiceCategoryRepository(),
		NewInMemoryWorkOrderRepository(),
		WithOrganizationConfigReader(stubOrgConfig{prefix: "AME", currency: "AED"}),
		WithClock(func() time.Time { return time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC) }),
	)

	cat, err := svc.CreateServiceCategory(ctx, "org-1", CreateServiceCategoryInput{
		Name: "Home Appliances",
		Code: "APPLIANCE",
	})
	if err != nil {
		t.Fatalf("CreateServiceCategory() error = %v", err)
	}

	// Create work order with idempotency key
	wo1, err := svc.CreateWorkOrder(ctx, "org-1", CreateWorkOrderInput{
		CustomerID:     "cust-1",
		CategoryID:     cat.ID,
		ItemName:       "Espresso Machine",
		ReportedIssue:  "No steam pressure",
		ActorUserID:    "user-1",
		IdempotencyKey: "wo-idem-1",
	})
	if err != nil {
		t.Fatalf("CreateWorkOrder() error = %v", err)
	}
	if wo1.ReferenceID != "AME-000001" {
		t.Fatalf("ReferenceID = %q, want AME-000001", wo1.ReferenceID)
	}
	if wo1.Status != domain.StatusReceived || wo1.Version != 1 || wo1.CurrencyCode != "AED" {
		t.Fatalf("unexpected initial work order: %+v", wo1)
	}

	// Idempotent retry returns exact same work order without advancing sequence
	wo1Dup, err := svc.CreateWorkOrder(ctx, "org-1", CreateWorkOrderInput{
		CustomerID:     "cust-1",
		CategoryID:     cat.ID,
		ItemName:       "Espresso Machine",
		ReportedIssue:  "No steam pressure",
		ActorUserID:    "user-1",
		IdempotencyKey: "wo-idem-1",
	})
	if err != nil {
		t.Fatalf("CreateWorkOrder(idempotent) error = %v", err)
	}
	if wo1Dup.ID != wo1.ID || wo1Dup.ReferenceID != wo1.ReferenceID {
		t.Fatalf("idempotent retry mismatch: got %+v, want %+v", wo1Dup, wo1)
	}

	// Second work order gets AME-000002
	wo2, err := svc.CreateWorkOrder(ctx, "org-1", CreateWorkOrderInput{
		CustomerID:    "cust-1",
		CategoryID:    cat.ID,
		ItemName:      "Air Fryer",
		ReportedIssue: "Does not power on",
		ActorUserID:   "user-1",
	})
	if err != nil {
		t.Fatalf("CreateWorkOrder(wo2) error = %v", err)
	}
	if wo2.ReferenceID != "AME-000002" {
		t.Fatalf("wo2.ReferenceID = %q, want AME-000002", wo2.ReferenceID)
	}

	// Execute full happy path transitions using uppercase & lowercase actions
	steps := []struct {
		action string
		want   domain.Status
	}{
		{"START_INSPECTION", domain.StatusUnderInspection},
		{"SEND_QUOTATION", domain.StatusAwaitingCustomerApproval},
		{"APPROVE_QUOTATION", domain.StatusApprovedWaitingForService},
		{"START_SERVICE", domain.StatusServiceInProgress},
		{"MARK_READY_FOR_COLLECTION", domain.StatusReadyForCollection},
		{"DELIVER", domain.StatusDelivered},
		{"CLOSE", domain.StatusClosed},
	}

	curr := wo1
	for _, st := range steps {
		next, err := svc.ExecuteTransition(ctx, "org-1", curr.ID, TransitionInput{
			Action:          st.action,
			ExpectedVersion: curr.Version,
			ActorUserID:     "user-1",
		})
		if err != nil {
			t.Fatalf("ExecuteTransition(%s) error = %v", st.action, err)
		}
		if next.Status != st.want || next.Version != curr.Version+1 {
			t.Fatalf("after %s: status=%s version=%d, want %s v%d", st.action, next.Status, next.Version, st.want, curr.Version+1)
		}
		curr = next
	}
	if len(curr.History) != len(steps)+1 {
		t.Fatalf("expected %d history entries, got %d", len(steps)+1, len(curr.History))
	}

	// Stale expected_version MUST return ErrVersionConflict (409)
	if _, err := svc.ExecuteTransition(ctx, "org-1", wo2.ID, TransitionInput{
		Action:          "START_INSPECTION",
		ExpectedVersion: 1,
		ActorUserID:     "user-1",
		IdempotencyKey:  "tr-1",
	}); err != nil {
		t.Fatalf("transition wo2 v1 error = %v", err)
	}
	if _, err := svc.ExecuteTransition(ctx, "org-1", wo2.ID, TransitionInput{
		Action:          "SEND_QUOTATION",
		ExpectedVersion: 1, // stale!
		ActorUserID:     "user-1",
	}); !errors.Is(err, domain.ErrVersionConflict) {
		t.Fatalf("expected ErrVersionConflict on stale version, got %v", err)
	}

	// Idempotent transition retry returns saved snapshot even though current version is 2
	replay, err := svc.ExecuteTransition(ctx, "org-1", wo2.ID, TransitionInput{
		Action:          "START_INSPECTION",
		ExpectedVersion: 1,
		ActorUserID:     "user-1",
		IdempotencyKey:  "tr-1",
	})
	if err != nil {
		t.Fatalf("idempotent transition replay error = %v", err)
	}
	if replay.Version != 2 || replay.Status != domain.StatusUnderInspection {
		t.Fatalf("unexpected idempotent transition replay: %+v", replay)
	}
}

func TestWorkOrderService_ConcurrentReferenceIDUniqueness(t *testing.T) {
	ctx := context.Background()
	svc := NewService(
		NewInMemoryServiceCategoryRepository(),
		NewInMemoryWorkOrderRepository(),
		WithOrganizationConfigReader(stubOrgConfig{prefix: "SFX", includeYear: true, currency: "AED"}),
		WithClock(func() time.Time { return time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC) }),
	)

	cat, err := svc.CreateServiceCategory(ctx, "org-1", CreateServiceCategoryInput{
		Name: "Mobile Phones",
		Code: "MOBILE",
	})
	if err != nil {
		t.Fatalf("CreateServiceCategory() error = %v", err)
	}

	const workers = 25
	var wg sync.WaitGroup
	refs := make(chan string, workers)
	errs := make(chan error, workers)

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wo, err := svc.CreateWorkOrder(ctx, "org-1", CreateWorkOrderInput{
				CustomerID:    "cust-1",
				CategoryID:    cat.ID,
				ItemName:      "Phone",
				ReportedIssue: "Cracked screen",
				ActorUserID:   "user-1",
			})
			if err != nil {
				errs <- err
				return
			}
			refs <- wo.ReferenceID
		}()
	}
	wg.Wait()
	close(refs)
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent CreateWorkOrder error = %v", err)
	}

	seen := make(map[string]struct{}, workers)
	for ref := range refs {
		if _, dup := seen[ref]; dup {
			t.Fatalf("duplicate reference ID generated: %s", ref)
		}
		seen[ref] = struct{}{}
	}
	if len(seen) != workers {
		t.Fatalf("expected %d unique reference IDs, got %d", workers, len(seen))
	}
}

func TestWorkOrderService_CrossTenantIsolationAndEntitlements(t *testing.T) {
	ctx := context.Background()
	svc := NewService(NewInMemoryServiceCategoryRepository(), NewInMemoryWorkOrderRepository())

	catA, err := svc.CreateServiceCategory(ctx, "org-a", CreateServiceCategoryInput{Name: "Laptops", Code: "LAPTOP"})
	if err != nil {
		t.Fatalf("CreateServiceCategory(org-a) error = %v", err)
	}
	woA, err := svc.CreateWorkOrder(ctx, "org-a", CreateWorkOrderInput{
		CustomerID:    "cust-a",
		CategoryID:    catA.ID,
		ItemName:      "MacBook Pro",
		ReportedIssue: "Battery replacement",
		ActorUserID:   "user-a",
	})
	if err != nil {
		t.Fatalf("CreateWorkOrder(org-a) error = %v", err)
	}

	// Tenant B cannot get or transition Tenant A's work order
	if _, err := svc.GetWorkOrder(ctx, "org-b", woA.ID); !errors.Is(err, domain.ErrWorkOrderNotFound) {
		t.Fatalf("expected ErrWorkOrderNotFound for cross-tenant get, got %v", err)
	}
	if _, err := svc.ExecuteTransition(ctx, "org-b", woA.ID, TransitionInput{
		Action:          "START_INSPECTION",
		ExpectedVersion: 1,
		ActorUserID:     "user-b",
	}); !errors.Is(err, domain.ErrWorkOrderNotFound) {
		t.Fatalf("expected ErrWorkOrderNotFound for cross-tenant transition, got %v", err)
	}

	// Tenant B cannot use Tenant A's category ID
	if _, err := svc.CreateWorkOrder(ctx, "org-b", CreateWorkOrderInput{
		CustomerID:    "cust-b",
		CategoryID:    catA.ID,
		ItemName:      "Laptop",
		ReportedIssue: "Screen issue",
		ActorUserID:   "user-b",
	}); !errors.Is(err, domain.ErrInvalidWorkOrder) {
		t.Fatalf("expected ErrInvalidWorkOrder for cross-tenant category, got %v", err)
	}

	// Expired/suspended subscription blocks writes
	blockedSvc := NewService(
		NewInMemoryServiceCategoryRepository(),
		NewInMemoryWorkOrderRepository(),
		WithEntitlementsChecker(stubEntitlements{err: domain.ErrSubscriptionReadOnly}),
	)
	if _, err := blockedSvc.CreateServiceCategory(ctx, "org-expired", CreateServiceCategoryInput{
		Name: "Audio",
		Code: "AUDIO",
	}); !errors.Is(err, domain.ErrSubscriptionReadOnly) {
		t.Fatalf("expected ErrSubscriptionReadOnly, got %v", err)
	}
}
