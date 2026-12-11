package tenant

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
)

func TestProvisionerHappyPathAndIdempotentRerun(t *testing.T) {
	db := newFakeDB()
	orgID := "01945c1a-7b2e-7000-8a11-123456789abc"
	db.addOrg(fakeOrg{
		ID:                 orgID,
		ProvisioningStatus: "PENDING",
		SchemaVersion:      0,
	})

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	prov, err := NewProvisioner(db, ProvisionerConfig{Logger: logger})
	if err != nil {
		t.Fatalf("NewProvisioner error: %v", err)
	}

	res, err := prov.Provision(context.Background(), ProvisionRequest{OrganizationID: orgID})
	if err != nil {
		t.Fatalf("Provision error: %v", err)
	}

	if err := ValidateSchemaName(res.SchemaName); err != nil {
		t.Fatalf("invalid generated schema %q: %v", res.SchemaName, err)
	}
	if res.Status != "READY" {
		t.Errorf("Status = %q, want READY", res.Status)
	}
	if res.AppliedVersion < 2 || res.MigrationsRun < 2 {
		t.Errorf("expected >=2 migrations applied, got version=%d run=%d", res.AppliedVersion, res.MigrationsRun)
	}
	if db.sessionSetDetected {
		t.Fatal("session-level SET search_path must never be executed")
	}

	// Verify organization marked READY with latest schema_version.
	org := db.orgs[orgID]
	if org.ProvisioningStatus != "READY" || org.SchemaVersion != res.AppliedVersion {
		t.Errorf("unexpected org state: %+v", org)
	}

	// Verify provisioning run marked COMPLETED.
	run := db.runs[res.RunID]
	if run == nil || run.Status != "COMPLETED" || run.AppliedVersion != res.AppliedVersion {
		t.Errorf("unexpected run state: %+v", run)
	}

	// Verify default service categories seeded.
	if got := len(db.tenantCategories[res.SchemaName]); got != len(DefaultServiceCategories()) {
		t.Errorf("seeded categories = %d, want %d", got, len(DefaultServiceCategories()))
	}

	// Verify least-privilege grants issued for tevvit_app and tevvit_worker.
	grantsJoined := strings.Join(db.grants["all"], "\n")
	for _, role := range []string{DefaultAppRole, DefaultWorkerRole} {
		wantUsage := `GRANT USAGE ON SCHEMA "` + res.SchemaName + `" TO "` + role + `"`
		if !strings.Contains(grantsJoined, wantUsage) {
			t.Errorf("missing USAGE grant for %s", role)
		}
		wantDML := `GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA "` + res.SchemaName + `" TO "` + role + `"`
		if !strings.Contains(grantsJoined, wantDML) {
			t.Errorf("missing DML grant for %s", role)
		}
	}

	// Idempotent re-run against the same schema should skip already applied migrations.
	res2, err := prov.Provision(context.Background(), ProvisionRequest{
		OrganizationID: orgID,
		SchemaName:     res.SchemaName,
	})
	if err != nil {
		t.Fatalf("idempotent re-provision error: %v", err)
	}
	if res2.MigrationsRun != 0 {
		t.Errorf("expected 0 migrations on idempotent re-run, got %d", res2.MigrationsRun)
	}
	if res2.AppliedVersion != res.AppliedVersion {
		t.Errorf("expected applied version %d, got %d", res.AppliedVersion, res2.AppliedVersion)
	}
}

func TestProvisionerFailureMarksFailedAndNeverReady(t *testing.T) {
	db := newFakeDB()
	orgID := "01945c1a-7b2e-7000-8a11-999999999999"
	db.addOrg(fakeOrg{
		ID:                 orgID,
		ProvisioningStatus: "PENDING",
		SchemaVersion:      0,
	})

	db.failExecHook = func(_ string, query string, _ []any) error {
		if strings.Contains(query, "product_tour_progress") {
			return errors.New("simulated DDL failure on migration 2")
		}
		return nil
	}

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	prov, err := NewProvisioner(db, ProvisionerConfig{Logger: logger})
	if err != nil {
		t.Fatalf("NewProvisioner error: %v", err)
	}

	res, err := prov.Provision(context.Background(), ProvisionRequest{
		OrganizationID: orgID,
		SchemaName:     "tenant_deadbeef0102",
	})
	if err == nil {
		t.Fatal("expected Provision error on DDL failure")
	}
	if res.Status != "FAILED" {
		t.Errorf("result.Status = %q, want FAILED", res.Status)
	}

	org := db.orgs[orgID]
	if org.ProvisioningStatus != "FAILED" {
		t.Errorf("org.ProvisioningStatus = %q, want FAILED (must never leave READY)", org.ProvisioningStatus)
	}
	if org.SchemaVersion != 0 {
		t.Errorf("org.SchemaVersion = %d, want 0", org.SchemaVersion)
	}

	run := db.runs[res.RunID]
	if run == nil || run.Status != "FAILED" || !strings.Contains(run.ErrorMessage, "simulated DDL failure") {
		t.Errorf("unexpected failed run record: %+v", run)
	}
	if db.rolledBackTxs == 0 {
		t.Error("expected failed migration transaction to be rolled back")
	}
}

func TestProvisionerRejectsInvalidConfigAndInputs(t *testing.T) {
	db := newFakeDB()

	if _, err := NewProvisioner(db, ProvisionerConfig{AppRole: "bad; DROP SCHEMA platform"}); !errors.Is(err, ErrInvalidRoleName) {
		t.Errorf("expected ErrInvalidRoleName for app role injection, got %v", err)
	}
	if _, err := NewProvisioner(db, ProvisionerConfig{WorkerRole: "BAD_ROLE"}); !errors.Is(err, ErrInvalidRoleName) {
		t.Errorf("expected ErrInvalidRoleName for worker role, got %v", err)
	}

	prov, err := NewProvisioner(db, ProvisionerConfig{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := prov.Provision(context.Background(), ProvisionRequest{
		OrganizationID: "org-1",
		SchemaName:     "tenant_bad; DROP TABLE platform.users;",
	}); !errors.Is(err, ErrInvalidSchemaName) {
		t.Errorf("expected ErrInvalidSchemaName, got %v", err)
	}
}
