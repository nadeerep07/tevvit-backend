package tenant

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestReferenceSequenceGeneratorFormatting(t *testing.T) {
	db := newFakeDB()
	fixedClock := func() time.Time { return time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC) }
	gen := NewReferenceSequenceGeneratorWithClock(fixedClock)

	ctx, err := WithInfo(context.Background(), Info{
		OrganizationID: "org-1",
		SchemaName:     "tenant_a81f02c9",
	})
	if err != nil {
		t.Fatalf("WithInfo error: %v", err)
	}

	var id1, id2, yearID string
	err = WithTenantTx(ctx, db, func(ctx context.Context, tx Tx) error {
		var err error
		id1, err = gen.NextReferenceID(ctx, tx, "work_order", ReferenceFormat{Prefix: "AME", Padding: 6, IncludeYear: false})
		if err != nil {
			return err
		}
		id2, err = gen.NextReferenceID(ctx, tx, "work_order", ReferenceFormat{Prefix: "AME", Padding: 6, IncludeYear: false})
		if err != nil {
			return err
		}
		yearID, err = gen.NextReferenceID(ctx, tx, "work_order", ReferenceFormat{Prefix: "SFX", Padding: 6, IncludeYear: true})
		return err
	})
	if err != nil {
		t.Fatalf("WithTenantTx error: %v", err)
	}

	if id1 != "AME-000001" {
		t.Errorf("id1 = %q, want AME-000001", id1)
	}
	if id2 != "AME-000002" {
		t.Errorf("id2 = %q, want AME-000002", id2)
	}
	if yearID != "SFX-2026-000001" {
		t.Errorf("yearID = %q, want SFX-2026-000001", yearID)
	}

	// Ensure atomic UPSERT SQL is used and SELECT MAX is never used.
	if strings.Contains(strings.ToUpper(AtomicReferenceSequenceSQL), "SELECT MAX") {
		t.Fatal("AtomicReferenceSequenceSQL must never use SELECT MAX")
	}
	if !strings.Contains(AtomicReferenceSequenceSQL, "ON CONFLICT (entity_type, scope_key)") {
		t.Fatal("AtomicReferenceSequenceSQL must use ON CONFLICT (entity_type, scope_key) DO UPDATE")
	}
}

func TestReferenceSequenceGeneratorValidation(t *testing.T) {
	db := newFakeDB()
	gen := NewReferenceSequenceGenerator()
	tx, _ := db.BeginTx(context.Background())

	if _, err := gen.NextReferenceID(context.Background(), tx, "", ReferenceFormat{Prefix: "AME"}); !errors.Is(err, ErrInvalidReferenceFormat) {
		t.Errorf("expected ErrInvalidReferenceFormat for empty entityType, got %v", err)
	}
	if _, err := gen.NextReferenceID(context.Background(), tx, "work_order", ReferenceFormat{Prefix: ""}); !errors.Is(err, ErrInvalidReferenceFormat) {
		t.Errorf("expected ErrInvalidReferenceFormat for empty prefix, got %v", err)
	}
	if _, err := gen.NextReferenceID(context.Background(), tx, "work_order", ReferenceFormat{Prefix: "AME", Padding: 2}); !errors.Is(err, ErrInvalidReferenceFormat) {
		t.Errorf("expected ErrInvalidReferenceFormat for padding < 4, got %v", err)
	}
}

func TestReferenceSequenceGeneratorConcurrent50Goroutines(t *testing.T) {
	db := newFakeDB()
	gen := NewReferenceSequenceGeneratorWithClock(func() time.Time {
		return time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	})

	ctx, err := WithInfo(context.Background(), Info{
		OrganizationID: "org-concurrent",
		SchemaName:     "tenant_c0ffee123456",
	})
	if err != nil {
		t.Fatalf("WithInfo error: %v", err)
	}

	const workers = 50
	const perWorker = 5
	const total = workers * perWorker

	results := make(chan string, total)
	errs := make(chan error, total)

	var wg sync.WaitGroup
	wg.Add(workers)
	for w := 0; w < workers; w++ {
		go func() {
			defer wg.Done()
			for i := 0; i < perWorker; i++ {
				var refID string
				err := WithTenantTx(ctx, db, func(ctx context.Context, tx Tx) error {
					var genErr error
					refID, genErr = gen.NextReferenceID(ctx, tx, "work_order", ReferenceFormat{
						Prefix:      "TVT",
						Padding:     6,
						IncludeYear: true,
					})
					return genErr
				})
				if err != nil {
					errs <- err
					return
				}
				results <- refID
			}
		}()
	}

	wg.Wait()
	close(results)
	close(errs)

	for err := range errs {
		t.Fatalf("concurrent NextReferenceID error: %v", err)
	}

	seen := make(map[string]struct{}, total)
	for id := range results {
		if _, dup := seen[id]; dup {
			t.Fatalf("duplicate reference ID generated under concurrency: %q", id)
		}
		seen[id] = struct{}{}
	}

	if len(seen) != total {
		t.Fatalf("unique IDs = %d, want %d", len(seen), total)
	}

	// Verify gap-free monotonic sequence 1..total.
	for i := 1; i <= total; i++ {
		want := fmt.Sprintf("TVT-2026-%06d", i)
		if _, ok := seen[want]; !ok {
			t.Errorf("missing expected sequence ID %q", want)
		}
	}
}
