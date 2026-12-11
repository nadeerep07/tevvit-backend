package tenant

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/tevvit/tevvit-backend/migrations"
)

// ErrFleetMigrationPartialFailure indicates one or more tenants failed migration while others may have succeeded.
var ErrFleetMigrationPartialFailure = errors.New("fleet tenant migration completed with partial failures")

// TenantTarget represents an organization schema managed by the fleet migrator.
type TenantTarget struct {
	OrganizationID     string
	SchemaName         string
	ProvisioningStatus string
	SchemaVersion      int
}

// PlatformMigrationReport summarizes a platform migration execution.
type PlatformMigrationReport struct {
	AppliedVersions []int
	SkippedVersions []int
	LatestVersion   int
	DryRun          bool
}

// TenantMigrationResult records the isolated migration outcome for a single tenant schema.
type TenantMigrationResult struct {
	OrganizationID  string
	SchemaName      string
	PreviousVersion int
	AppliedVersion  int
	MigrationsRun   int
	Status          string // "UP_TO_DATE", "MIGRATED", "DRY_RUN", "FAILED"
	Err             error
}

// FleetMigrationReport summarizes a fleet-wide tenant migration run.
type FleetMigrationReport struct {
	TotalTenants  int
	Succeeded     int
	Failed        int
	Skipped       int
	TargetVersion int
	DryRun        bool
	Results       []TenantMigrationResult
}

// FleetStatusReport summarizes platform and tenant schema versions across the fleet.
type FleetStatusReport struct {
	PlatformVersion       int
	PlatformTargetVersion int
	TenantTargetVersion   int
	Tenants               []TenantTarget
}

// FleetMigratorConfig configures the platform and fleet tenant migrator.
type FleetMigratorConfig struct {
	PlatformMigrations []migrations.Migration
	TenantMigrations   []migrations.Migration
	Logger             *slog.Logger
}

// FleetMigrator executes global platform migrations and failure-isolated fleet tenant migrations.
type FleetMigrator struct {
	starter      TxStarter
	platformMigs []migrations.Migration
	tenantMigs   []migrations.Migration
	logger       *slog.Logger
}

// NewFleetMigrator constructs a FleetMigrator with embedded migrations by default.
func NewFleetMigrator(starter TxStarter, cfg FleetMigratorConfig) (*FleetMigrator, error) {
	if starter == nil {
		return nil, errors.New("fleet migrator TxStarter must not be nil")
	}

	platformMigs := cfg.PlatformMigrations
	if platformMigs == nil {
		var err error
		platformMigs, err = migrations.Platform()
		if err != nil {
			return nil, fmt.Errorf("load embedded platform migrations: %w", err)
		}
	}

	tenantMigs := cfg.TenantMigrations
	if tenantMigs == nil {
		var err error
		tenantMigs, err = migrations.Tenant()
		if err != nil {
			return nil, fmt.Errorf("load embedded tenant migrations: %w", err)
		}
	}

	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	return &FleetMigrator{
		starter:      starter,
		platformMigs: platformMigs,
		tenantMigs:   tenantMigs,
		logger:       logger,
	}, nil
}

// MigratePlatform applies all pending global platform migrations in deterministic version order.
func (m *FleetMigrator) MigratePlatform(ctx context.Context, dryRun bool) (PlatformMigrationReport, error) {
	report := PlatformMigrationReport{
		DryRun: dryRun,
	}

	applied, err := m.loadPlatformAppliedVersions(ctx, dryRun)
	if err != nil {
		return report, err
	}
	for v := range applied {
		if v > report.LatestVersion {
			report.LatestVersion = v
		}
	}

	for _, mig := range m.platformMigs {
		if applied[mig.Version] {
			report.SkippedVersions = append(report.SkippedVersions, mig.Version)
			continue
		}

		if dryRun {
			m.logger.Info("dry-run: pending platform migration",
				"version", mig.Version,
				"name", mig.Name,
			)
			report.AppliedVersions = append(report.AppliedVersions, mig.Version)
			if mig.Version > report.LatestVersion {
				report.LatestVersion = mig.Version
			}
			continue
		}

		if err := withPlatformTx(ctx, m.starter, func(ctx context.Context, tx Tx) error {
			if err := tx.Exec(ctx, mig.UpSQL); err != nil {
				return fmt.Errorf("execute platform migration %05d_%s: %w", mig.Version, mig.Name, err)
			}
			if err := tx.Exec(ctx, `
INSERT INTO platform.schema_migrations (version, name)
VALUES ($1, $2)
ON CONFLICT (version) DO NOTHING`, mig.Version, mig.Name); err != nil {
				return fmt.Errorf("record platform migration %05d_%s: %w", mig.Version, mig.Name, err)
			}
			return nil
		}); err != nil {
			return report, err
		}

		report.AppliedVersions = append(report.AppliedVersions, mig.Version)
		if mig.Version > report.LatestVersion {
			report.LatestVersion = mig.Version
		}
		m.logger.Info("applied platform migration",
			"version", mig.Version,
			"name", mig.Name,
		)
	}

	return report, nil
}

// MigrateTenants iterates over all READY tenants and applies pending tenant migrations
// with strict per-tenant failure isolation: a failure in one tenant rolls back cleanly
// without advancing its schema_version and does not corrupt or halt other tenants.
func (m *FleetMigrator) MigrateTenants(ctx context.Context, dryRun bool) (FleetMigrationReport, error) {
	targetVersion := migrations.LatestVersion(m.tenantMigs)
	report := FleetMigrationReport{
		TargetVersion: targetVersion,
		DryRun:        dryRun,
	}

	tenants, err := m.listReadyTenants(ctx)
	if err != nil {
		return report, err
	}
	report.TotalTenants = len(tenants)

	for _, t := range tenants {
		res := m.migrateSingleTenant(ctx, t, dryRun)
		report.Results = append(report.Results, res)
		switch res.Status {
		case "FAILED":
			report.Failed++
		case "UP_TO_DATE":
			report.Skipped++
			report.Succeeded++
		default:
			report.Succeeded++
		}
	}

	if report.Failed > 0 {
		return report, fmt.Errorf("%w: %d of %d tenants failed", ErrFleetMigrationPartialFailure, report.Failed, report.TotalTenants)
	}
	return report, nil
}

// MigrateAll runs platform migrations first, then fleet tenant migrations.
func (m *FleetMigrator) MigrateAll(ctx context.Context, dryRun bool) (PlatformMigrationReport, FleetMigrationReport, error) {
	platReport, err := m.MigratePlatform(ctx, dryRun)
	if err != nil {
		return platReport, FleetMigrationReport{}, err
	}
	fleetReport, err := m.MigrateTenants(ctx, dryRun)
	return platReport, fleetReport, err
}

// Status reports current platform migration version and all tenant schema versions.
func (m *FleetMigrator) Status(ctx context.Context) (FleetStatusReport, error) {
	status := FleetStatusReport{
		PlatformTargetVersion: migrations.LatestVersion(m.platformMigs),
		TenantTargetVersion:   migrations.LatestVersion(m.tenantMigs),
	}

	applied, err := m.loadPlatformAppliedVersions(ctx, true)
	if err != nil {
		return status, err
	}
	for v := range applied {
		if v > status.PlatformVersion {
			status.PlatformVersion = v
		}
	}

	tenants, err := m.listAllTenants(ctx)
	if err != nil {
		return status, err
	}
	status.Tenants = tenants
	return status, nil
}

func (m *FleetMigrator) migrateSingleTenant(ctx context.Context, target TenantTarget, dryRun bool) TenantMigrationResult {
	res := TenantMigrationResult{
		OrganizationID:  target.OrganizationID,
		SchemaName:      target.SchemaName,
		PreviousVersion: target.SchemaVersion,
		AppliedVersion:  target.SchemaVersion,
	}

	if err := ValidateSchemaName(target.SchemaName); err != nil {
		res.Status = "FAILED"
		res.Err = err
		return res
	}

	if dryRun {
		pending := 0
		latest := target.SchemaVersion
		for _, mig := range m.tenantMigs {
			if mig.Version > target.SchemaVersion {
				pending++
				if mig.Version > latest {
					latest = mig.Version
				}
			}
		}
		if pending == 0 {
			res.Status = "UP_TO_DATE"
			return res
		}
		res.AppliedVersion = latest
		res.MigrationsRun = pending
		res.Status = "DRY_RUN"
		m.logger.Info("dry-run: pending tenant migrations",
			"organization_id", target.OrganizationID,
			"schema_name", target.SchemaName,
			"from_version", target.SchemaVersion,
			"to_version", latest,
			"pending_count", pending,
		)
		return res
	}

	appliedSet, err := loadTenantAppliedVersions(ctx, m.starter, target.SchemaName)
	if err != nil {
		res.Status = "FAILED"
		res.Err = err
		m.logger.Error("failed loading tenant migration state",
			"organization_id", target.OrganizationID,
			"schema_name", target.SchemaName,
			"error", err,
		)
		return res
	}

	currentVersion := target.SchemaVersion
	for v := range appliedSet {
		if v > currentVersion {
			currentVersion = v
		}
	}

	pendingMigs := make([]migrations.Migration, 0)
	for _, mig := range m.tenantMigs {
		if !appliedSet[mig.Version] {
			pendingMigs = append(pendingMigs, mig)
		}
	}

	if len(pendingMigs) == 0 {
		res.AppliedVersion = currentVersion
		res.Status = "UP_TO_DATE"
		return res
	}

	for _, mig := range pendingMigs {
		if err := WithSchemaTx(ctx, m.starter, target.SchemaName, func(ctx context.Context, tx Tx) error {
			if err := tx.Exec(ctx, mig.UpSQL); err != nil {
				return fmt.Errorf("execute tenant migration %05d_%s in %s: %w", mig.Version, mig.Name, target.SchemaName, err)
			}
			if err := tx.Exec(ctx, `
INSERT INTO schema_migrations (version, name)
VALUES ($1, $2)
ON CONFLICT (version) DO NOTHING`, mig.Version, mig.Name); err != nil {
				return fmt.Errorf("record tenant migration %05d_%s in %s: %w", mig.Version, mig.Name, target.SchemaName, err)
			}
			return nil
		}); err != nil {
			res.Status = "FAILED"
			res.Err = err
			m.logger.Error("tenant migration failed; isolated from fleet",
				"organization_id", target.OrganizationID,
				"schema_name", target.SchemaName,
				"failed_version", mig.Version,
				"error", err,
			)
			return res
		}
		if mig.Version > currentVersion {
			currentVersion = mig.Version
		}
		res.MigrationsRun++
	}

	// Update platform.organizations.schema_version ONLY after all pending migrations succeed.
	if err := withPlatformTx(ctx, m.starter, func(ctx context.Context, tx Tx) error {
		return tx.Exec(ctx, `
UPDATE platform.organizations
SET schema_version = $1, updated_at = NOW()
WHERE id = $2`, currentVersion, target.OrganizationID)
	}); err != nil {
		res.Status = "FAILED"
		res.Err = fmt.Errorf("update organization schema_version: %w", err)
		return res
	}

	res.AppliedVersion = currentVersion
	res.Status = "MIGRATED"
	m.logger.Info("tenant schema migrated",
		"organization_id", target.OrganizationID,
		"schema_name", target.SchemaName,
		"applied_version", currentVersion,
		"migrations_run", res.MigrationsRun,
	)
	return res
}

func (m *FleetMigrator) loadPlatformAppliedVersions(ctx context.Context, readOnly bool) (map[int]bool, error) {
	applied := make(map[int]bool)
	err := withPlatformTx(ctx, m.starter, func(ctx context.Context, tx Tx) error {
		if !readOnly {
			if err := tx.Exec(ctx, `CREATE SCHEMA IF NOT EXISTS platform`); err != nil {
				return fmt.Errorf("ensure platform schema: %w", err)
			}
			if err := tx.Exec(ctx, `
CREATE TABLE IF NOT EXISTS platform.schema_migrations (
    version INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
)`); err != nil {
				return fmt.Errorf("ensure platform.schema_migrations: %w", err)
			}
		}

		rows, err := tx.Query(ctx, `SELECT version FROM platform.schema_migrations ORDER BY version ASC`)
		if err != nil {
			return fmt.Errorf("query platform.schema_migrations: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			var v int
			if err := rows.Scan(&v); err != nil {
				return fmt.Errorf("scan platform.schema_migrations version: %w", err)
			}
			applied[v] = true
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return applied, nil
}

func (m *FleetMigrator) listReadyTenants(ctx context.Context) ([]TenantTarget, error) {
	return m.queryTenants(ctx, `
SELECT id, schema_name, provisioning_status, schema_version
FROM platform.organizations
WHERE provisioning_status = 'READY'
ORDER BY created_at ASC, id ASC`)
}

func (m *FleetMigrator) listAllTenants(ctx context.Context) ([]TenantTarget, error) {
	return m.queryTenants(ctx, `
SELECT id, schema_name, provisioning_status, schema_version
FROM platform.organizations
ORDER BY created_at ASC, id ASC`)
}

func (m *FleetMigrator) queryTenants(ctx context.Context, query string) ([]TenantTarget, error) {
	var tenants []TenantTarget
	err := withPlatformTx(ctx, m.starter, func(ctx context.Context, tx Tx) error {
		rows, err := tx.Query(ctx, query)
		if err != nil {
			return fmt.Errorf("query organizations: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			var t TenantTarget
			if err := rows.Scan(&t.OrganizationID, &t.SchemaName, &t.ProvisioningStatus, &t.SchemaVersion); err != nil {
				return fmt.Errorf("scan organization target: %w", err)
			}
			tenants = append(tenants, t)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return tenants, nil
}
