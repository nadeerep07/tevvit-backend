package tenant

import (
	"context"
	"errors"
	"testing"
)

func TestValidateSchemaName(t *testing.T) {
	valid := []string{"tenant_a81f02c9", "tenant_0123456789abcdef"}
	for _, s := range valid {
		if err := ValidateSchemaName(s); err != nil {
			t.Errorf("expected valid schema %q, got error: %v", s, err)
		}
	}

	invalid := []string{
		"",
		"public",
		"platform",
		"tenant_short",
		"tenant_A81F02C9",
		"tenant_a81f02c9; DROP SCHEMA platform;",
		"acme-repair",
		"../tenant_a81f02c9",
	}
	for _, s := range invalid {
		if err := ValidateSchemaName(s); !errors.Is(err, ErrInvalidSchemaName) {
			t.Errorf("expected ErrInvalidSchemaName for %q, got: %v", s, err)
		}
	}
}

func TestBuildSetLocalSearchPathSQL(t *testing.T) {
	sqlStmt, err := BuildSetLocalSearchPathSQL("tenant_a81f02c9")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := `SET LOCAL search_path TO "tenant_a81f02c9", pg_catalog`
	if sqlStmt != want {
		t.Errorf("got %q, want %q", sqlStmt, want)
	}
}

func TestContextRoundTrip(t *testing.T) {
	if _, err := FromContext(context.Background()); !errors.Is(err, ErrMissingTenantContext) {
		t.Fatalf("expected ErrMissingTenantContext on empty context, got %v", err)
	}

	ctx, err := WithInfo(context.Background(), Info{
		OrganizationID: "01945c1a-7b2e-7000-8a11-123456789abc",
		SchemaName:     "tenant_a81f02c9",
	})
	if err != nil {
		t.Fatalf("unexpected WithInfo error: %v", err)
	}

	got, err := FromContext(ctx)
	if err != nil {
		t.Fatalf("unexpected FromContext error: %v", err)
	}
	if got.SchemaName != "tenant_a81f02c9" {
		t.Errorf("got schema %q, want tenant_a81f02c9", got.SchemaName)
	}
}
