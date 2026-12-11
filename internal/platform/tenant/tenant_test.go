package tenant

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestGenerateSchemaName(t *testing.T) {
	seen := make(map[string]struct{}, 100)
	for i := 0; i < 100; i++ {
		schema, err := GenerateSchemaName()
		if err != nil {
			t.Fatalf("GenerateSchemaName() error: %v", err)
		}
		if err := ValidateSchemaName(schema); err != nil {
			t.Fatalf("generated schema %q failed validation: %v", schema, err)
		}
		if !strings.HasPrefix(schema, "tenant_") || len(schema) != len("tenant_")+12 {
			t.Fatalf("expected tenant_<12_hex>, got %q", schema)
		}
		if _, dup := seen[schema]; dup {
			t.Fatalf("duplicate generated schema name: %q", schema)
		}
		seen[schema] = struct{}{}
	}
}

func TestValidateRoleName(t *testing.T) {
	valid := []string{"tevvit_app", "tevvit_worker", "tevvit_owner", "role_1"}
	for _, r := range valid {
		if err := ValidateRoleName(r); err != nil {
			t.Errorf("expected valid role %q, got error: %v", r, err)
		}
	}

	invalid := []string{
		"",
		"1role",
		"Tevvit_App",
		"tevvit_app; DROP SCHEMA platform;--",
		`"tevvit_app"`,
		"tevvit-app",
		"tevvit app",
	}
	for _, r := range invalid {
		if err := ValidateRoleName(r); !errors.Is(err, ErrInvalidRoleName) {
			t.Errorf("expected ErrInvalidRoleName for %q, got: %v", r, err)
		}
	}
}

func TestNewUUIDv7(t *testing.T) {
	id, err := newUUIDv7(time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("newUUIDv7 error: %v", err)
	}
	if len(id) != 36 {
		t.Fatalf("expected 36-char UUID, got %q (len=%d)", id, len(id))
	}
	if id[14] != '7' {
		t.Errorf("expected UUID version 7 at index 14, got %q", id)
	}
}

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
