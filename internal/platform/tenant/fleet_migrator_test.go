package tenant

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
)

func TestFleetMigratorPlatformAndDryRun(t *testing.T) {
	db := newFakeDB()
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	migrator, err := NewFleetMigrator(db, FleetMigratorConfig{Logger: logger})
	if err != nil {
		t.Fatalf("NewFleetMigrator error: %v", err)
	}

	// Dry-run should report all platform migrations without applying them.
	dryReport, err := migrator.MigratePlatform(context.Background(), true)
	if err != nil {
		t.Fatalf("MigratePlatform(dryRun=true) error: %v", err)
	}
	if !dryReport.DryRun || len(dryReport.AppliedVersions) < 3 {
		t.Errorf("unexpected dry-run report: %+v", dryReport)
	}
	if len(db.platformMigrations) != 0 {
		t.Errorf("expected 0 applied platform migrations after dry-run, got %d", len(db.platformMigrations))
	}

	// Real run applies all platform migrations.
	report, err := migrator.MigratePlatform(context.Background(), false)
	if err != nil {
		t.Fatalf("MigratePlatform error: %v", err)
	}
	if len(report.AppliedVersions) < 3 || report.LatestVersion < 3 {
		t.Errorf("unexpected platform report: %+v", report)
	}

	// Re-run skips all already-applied platform migrations.
	rerun, err := migrator.MigratePlatform(context.Background(), false)
	if err != nil {
		t.Fatalf("MigratePlatform rerun error: %v", err)
	}
	if len(rerun.AppliedVersions) != 0 || len(rerun.SkippedVersions) != len(report.AppliedVersions) {
		t.Errorf("expected all migrations skipped on rerun, got %+v", rerun)
	}
}

func TestFleetMigratorPartialFailureIsolation(t *testing.T) {
	db := newFakeDB()
	db.addOrg(fakeOrg{ID: "org-1", SchemaName: "tenant_11111111", ProvisioningStatus: "READY", SchemaVersion: 1})
	db.addOrg(fakeOrg{ID: "org-2", SchemaName: "tenant_22222222", ProvisioningStatus: "READY", SchemaVersion: 1})
	db.addOrg(fakeOrg{ID: "org-3", SchemaName: "tenant_33333333", ProvisioningStatus: "READY", SchemaVersion: 1})
	// Non-ready org should not be touched by MigrateTenants.
	db.addOrg(fakeOrg{ID: "org-4", SchemaName: "tenant_44444444", ProvisioningStatus: "FAILED", SchemaVersion: 0})

	// Inject a failure ONLY for tenant_22222222 on migration 2.
	db.failExecHook = func(schema string, query string, _ []any) error {
		if schema == "tenant_22222222" && strings.Contains(query, "product_tour_progress") {
			return errors.New("lock timeout in tenant_22222222")
		}
		return nil
	}

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	migrator, err := NewFleetMigrator(db, FleetMigratorConfig{Logger: logger})
	if err != nil {
		t.Fatalf("NewFleetMigrator error: %v", err)
	}

	report, err := migrator.MigrateTenants(context.Background(), false)
	if !errors.Is(err, ErrFleetMigrationPartialFailure) {
		t.Fatalf("expected ErrFleetMigrationPartialFailure, got %v", err)
	}

	if report.TotalTenants != 3 || report.Succeeded != 2 || report.Failed != 1 {
		t.Fatalf("unexpected fleet summary: total=%d succeeded=%d failed=%d", report.TotalTenants, report.Succeeded, report.Failed)
	}

	// Tenant 1 & Tenant 3 succeeded and updated schema_version to latest.
	if db.orgs["org-1"].SchemaVersion != report.TargetVersion {
		t.Errorf("org-1 SchemaVersion = %d, want %d", db.orgs["org-1"].SchemaVersion, report.TargetVersion)
	}
	if db.orgs["org-3"].SchemaVersion != report.TargetVersion {
		t.Errorf("org-3 SchemaVersion = %d, want %d", db.orgs["org-3"].SchemaVersion, report.TargetVersion)
	}

	// Tenant 2 failed; schema_version MUST remain at 1.
	if db.orgs["org-2"].SchemaVersion != 1 {
		t.Errorf("org-2 SchemaVersion = %d, want 1 (must not advance on failure)", db.orgs["org-2"].SchemaVersion)
	}

	// Tenant 4 (not READY) untouched.
	if db.orgs["org-4"].SchemaVersion != 0 {
		t.Errorf("org-4 SchemaVersion = %d, want 0", db.orgs["org-4"].SchemaVersion)
	}

	if db.sessionSetDetected {
		t.Fatal("session-level SET search_path must never be executed")
	}

	// Verify Status reports all 4 orgs cleanly.
	status, err := migrator.Status(context.Background())
	if err != nil {
		t.Fatalf("Status error: %v", err)
	}
	if len(status.Tenants) != 4 {
		t.Errorf("Status tenants = %d, want 4", len(status.Tenants))
	}
}
