package tenant

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestWithTenantTxSuccess(t *testing.T) {
	db := newFakeDB()
	ctx, err := WithInfo(context.Background(), Info{
		OrganizationID: "01945c1a-7b2e-7000-8a11-123456789abc",
		SchemaName:     "tenant_a81f02c9",
	})
	if err != nil {
		t.Fatalf("WithInfo error: %v", err)
	}

	called := false
	err = WithTenantTx(ctx, db, func(ctx context.Context, tx Tx) error {
		called = true
		return tx.Exec(ctx, "SELECT 1")
	})
	if err != nil {
		t.Fatalf("WithTenantTx error: %v", err)
	}
	if !called {
		t.Fatal("expected callback to be invoked")
	}
	if db.committedTxs != 1 || db.rolledBackTxs != 0 {
		t.Errorf("committed=%d rolledBack=%d, want 1/0", db.committedTxs, db.rolledBackTxs)
	}
	if db.sessionSetDetected {
		t.Fatal("session-level SET search_path must never be executed")
	}
	if len(db.allExecutedSQL) < 2 || db.allExecutedSQL[0] != `SET LOCAL search_path TO "tenant_a81f02c9", pg_catalog` {
		t.Errorf("expected first statement to be SET LOCAL search_path, got %v", db.allExecutedSQL)
	}
}

func TestWithTenantTxMissingContext(t *testing.T) {
	db := newFakeDB()
	err := WithTenantTx(context.Background(), db, func(_ context.Context, _ Tx) error {
		t.Fatal("callback must not execute without verified tenant context")
		return nil
	})
	if !errors.Is(err, ErrMissingTenantContext) {
		t.Fatalf("expected ErrMissingTenantContext, got %v", err)
	}
	if db.committedTxs != 0 || db.rolledBackTxs != 0 {
		t.Errorf("expected no transactions started, got committed=%d rolledBack=%d", db.committedTxs, db.rolledBackTxs)
	}
}

func TestWithTenantTxRollbackOnCallbackError(t *testing.T) {
	db := newFakeDB()
	ctx, err := WithInfo(context.Background(), Info{
		OrganizationID: "01945c1a-7b2e-7000-8a11-123456789abc",
		SchemaName:     "tenant_a81f02c9",
	})
	if err != nil {
		t.Fatalf("WithInfo error: %v", err)
	}

	wantErr := errors.New("business rule violation")
	err = WithTenantTx(ctx, db, func(_ context.Context, _ Tx) error {
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected %v, got %v", wantErr, err)
	}
	if db.committedTxs != 0 || db.rolledBackTxs != 1 {
		t.Errorf("committed=%d rolledBack=%d, want 0/1", db.committedTxs, db.rolledBackTxs)
	}
}

func TestWithTenantTxRollbackOnSetLocalFailure(t *testing.T) {
	db := newFakeDB()
	db.failExecHook = func(_ string, query string, _ []any) error {
		if strings.HasPrefix(query, "SET LOCAL") {
			return errors.New("schema does not exist")
		}
		return nil
	}

	ctx, err := WithInfo(context.Background(), Info{
		OrganizationID: "01945c1a-7b2e-7000-8a11-123456789abc",
		SchemaName:     "tenant_a81f02c9",
	})
	if err != nil {
		t.Fatalf("WithInfo error: %v", err)
	}

	err = WithTenantTx(ctx, db, func(_ context.Context, _ Tx) error {
		t.Fatal("callback must not execute when SET LOCAL fails")
		return nil
	})
	if err == nil {
		t.Fatal("expected error when SET LOCAL fails")
	}
	if db.committedTxs != 0 || db.rolledBackTxs != 1 {
		t.Errorf("committed=%d rolledBack=%d, want 0/1", db.committedTxs, db.rolledBackTxs)
	}
}

func TestWithTenantTxRollbackOnPanic(t *testing.T) {
	db := newFakeDB()
	ctx, err := WithInfo(context.Background(), Info{
		OrganizationID: "01945c1a-7b2e-7000-8a11-123456789abc",
		SchemaName:     "tenant_a81f02c9",
	})
	if err != nil {
		t.Fatalf("WithInfo error: %v", err)
	}

	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic to be re-raised")
		}
		if db.committedTxs != 0 || db.rolledBackTxs != 1 {
			t.Errorf("expected rollback on panic, got committed=%d rolledBack=%d", db.committedTxs, db.rolledBackTxs)
		}
	}()

	_ = WithTenantTx(ctx, db, func(_ context.Context, _ Tx) error {
		panic("unexpected failure")
	})
}
