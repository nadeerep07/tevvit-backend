package tenant

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/tevvit/tevvit-backend/migrations"
)

const (
	// DefaultAppRole is the least-privilege PostgreSQL runtime role for the API server.
	DefaultAppRole = "tevvit_app"
	// DefaultWorkerRole is the least-privilege PostgreSQL runtime role for background workers.
	DefaultWorkerRole = "tevvit_worker"
)

// DefaultCategory represents a default service category seeded into newly provisioned tenant schemas.
type DefaultCategory struct {
	ID   string
	Name string
	Code string
}

// DefaultServiceCategories returns the default generic/electronics repair categories seeded during provisioning.
func DefaultServiceCategories() []DefaultCategory {
	return []DefaultCategory{
		{ID: "01950000-0000-7000-8000-000000000001", Name: "Smartphones & Tablets", Code: "SMARTPHONES"},
		{ID: "01950000-0000-7000-8000-000000000002", Name: "Laptops & Computers", Code: "LAPTOPS"},
		{ID: "01950000-0000-7000-8000-000000000003", Name: "Home Appliances", Code: "APPLIANCES"},
		{ID: "01950000-0000-7000-8000-000000000004", Name: "General Electronics", Code: "GENERAL"},
	}
}

// ProvisionRequest specifies parameters for provisioning a single tenant schema.
type ProvisionRequest struct {
	OrganizationID string
	// SchemaName is optional. If empty, an immutable tenant_<12_hex> name is generated.
	SchemaName string
}

// ProvisionResult reports the outcome of a completed tenant provisioning run.
type ProvisionResult struct {
	RunID          string
	OrganizationID string
	SchemaName     string
	AppliedVersion int
	MigrationsRun  int
	Status         string
}

// ProvisionerConfig configures the automated tenant schema provisioner.
type ProvisionerConfig struct {
	AppRole          string
	WorkerRole       string
	TenantMigrations []migrations.Migration
	Categories       []DefaultCategory
	Logger           *slog.Logger
	Clock            func() time.Time
}

// Provisioner automates end-to-end PostgreSQL schema provisioning for Tevvit tenants.
type Provisioner struct {
	starter    TxStarter
	appRole    string
	workerRole string
	migs       []migrations.Migration
	categories []DefaultCategory
	logger     *slog.Logger
	clock      func() time.Time
}

// NewProvisioner constructs a validated Provisioner.
func NewProvisioner(starter TxStarter, cfg ProvisionerConfig) (*Provisioner, error) {
	if starter == nil {
		return nil, errors.New("provisioner TxStarter must not be nil")
	}

	appRole := cfg.AppRole
	if appRole == "" {
		appRole = DefaultAppRole
	}
	if err := ValidateRoleName(appRole); err != nil {
		return nil, fmt.Errorf("app role: %w", err)
	}

	workerRole := cfg.WorkerRole
	if workerRole == "" {
		workerRole = DefaultWorkerRole
	}
	if err := ValidateRoleName(workerRole); err != nil {
		return nil, fmt.Errorf("worker role: %w", err)
	}

	migs := cfg.TenantMigrations
	if migs == nil {
		var err error
		migs, err = migrations.Tenant()
		if err != nil {
			return nil, fmt.Errorf("load embedded tenant migrations: %w", err)
		}
	}

	categories := cfg.Categories
	if categories == nil {
		categories = DefaultServiceCategories()
	}

	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	clock := cfg.Clock
	if clock == nil {
		clock = func() time.Time { return time.Now().UTC() }
	}

	return &Provisioner{
		starter:    starter,
		appRole:    appRole,
		workerRole: workerRole,
		migs:       migs,
		categories: categories,
		logger:     logger,
		clock:      clock,
	}, nil
}

// Provision executes the full idempotent tenant schema provisioning lifecycle:
//  1. Generates or validates an immutable tenant_<hex> schema name.
//  2. Records platform.tenant_provisioning_runs (RUNNING) and marks organization RUNNING.
//  3. Creates the schema with a strictly validated quoted identifier.
//  4. Applies all tenant migrations inside transaction-local SET LOCAL search_path.
//  5. Seeds default service categories (idempotent ON CONFLICT DO NOTHING).
//  6. Grants least-privilege USAGE and DML to app and worker roles.
//  7. Marks organization READY with schema_version and run COMPLETED.
//
// On any failure, marks the run and organization FAILED with error details without leaving READY state.
func (p *Provisioner) Provision(ctx context.Context, req ProvisionRequest) (ProvisionResult, error) {
	orgID := strings.TrimSpace(req.OrganizationID)
	if orgID == "" {
		return ProvisionResult{}, errors.New("organization_id is required for tenant provisioning")
	}

	schemaName := strings.TrimSpace(req.SchemaName)
	if schemaName == "" {
		var err error
		schemaName, err = GenerateSchemaName()
		if err != nil {
			return ProvisionResult{}, err
		}
	} else if err := ValidateSchemaName(schemaName); err != nil {
		return ProvisionResult{}, err
	}

	runID, err := newUUIDv7(p.clock())
	if err != nil {
		return ProvisionResult{}, err
	}

	targetVersion := migrations.LatestVersion(p.migs)

	// Step 1: Record provisioning run as RUNNING in platform schema.
	if err := withPlatformTx(ctx, p.starter, func(ctx context.Context, tx Tx) error {
		if err := tx.Exec(ctx, `
INSERT INTO platform.tenant_provisioning_runs (id, organization_id, schema_name, status, target_version, applied_version, started_at)
VALUES ($1, $2, $3, 'RUNNING', $4, 0, NOW())`,
			runID, orgID, schemaName, targetVersion); err != nil {
			return fmt.Errorf("insert provisioning run: %w", err)
		}
		if err := tx.Exec(ctx, `
UPDATE platform.organizations
SET provisioning_status = 'RUNNING', updated_at = NOW()
WHERE id = $1`, orgID); err != nil {
			return fmt.Errorf("mark organization provisioning RUNNING: %w", err)
		}
		return nil
	}); err != nil {
		return ProvisionResult{}, err
	}

	appliedVersion := 0
	migrationsRun := 0

	fail := func(step string, cause error) (ProvisionResult, error) {
		wrapped := fmt.Errorf("provision tenant %s (org=%s) failed at %s: %w", schemaName, orgID, step, cause)
		p.logger.Error("tenant provisioning failed",
			"run_id", runID,
			"organization_id", orgID,
			"schema_name", schemaName,
			"step", step,
			"error", cause,
		)
		_ = withPlatformTx(ctx, p.starter, func(ctx context.Context, tx Tx) error {
			_ = tx.Exec(ctx, `
UPDATE platform.tenant_provisioning_runs
SET status = 'FAILED', applied_version = $1, error_message = $2, completed_at = NOW()
WHERE id = $3`, appliedVersion, wrapped.Error(), runID)
			_ = tx.Exec(ctx, `
UPDATE platform.organizations
SET provisioning_status = 'FAILED', updated_at = NOW()
WHERE id = $1`, orgID)
			return nil
		})
		return ProvisionResult{
			RunID:          runID,
			OrganizationID: orgID,
			SchemaName:     schemaName,
			AppliedVersion: appliedVersion,
			MigrationsRun:  migrationsRun,
			Status:         "FAILED",
		}, wrapped
	}

	// Step 2: Create tenant schema with strictly validated, double-quoted identifier.
	createSchemaSQL := fmt.Sprintf(`CREATE SCHEMA IF NOT EXISTS "%s"`, schemaName)
	if err := withPlatformTx(ctx, p.starter, func(ctx context.Context, tx Tx) error {
		return tx.Exec(ctx, createSchemaSQL)
	}); err != nil {
		return fail("create_schema", err)
	}

	// Step 3: Ensure tenant migration ledger and apply all pending tenant migrations inside SET LOCAL search_path.
	appliedSet, err := loadTenantAppliedVersions(ctx, p.starter, schemaName)
	if err != nil {
		return fail("init_tenant_schema_migrations", err)
	}
	for v := range appliedSet {
		if v > appliedVersion {
			appliedVersion = v
		}
	}

	for _, mig := range p.migs {
		if appliedSet[mig.Version] {
			continue
		}
		if err := WithSchemaTx(ctx, p.starter, schemaName, func(ctx context.Context, tx Tx) error {
			if err := tx.Exec(ctx, mig.UpSQL); err != nil {
				return fmt.Errorf("execute tenant migration %05d_%s: %w", mig.Version, mig.Name, err)
			}
			if err := tx.Exec(ctx, `
INSERT INTO schema_migrations (version, name)
VALUES ($1, $2)
ON CONFLICT (version) DO NOTHING`, mig.Version, mig.Name); err != nil {
				return fmt.Errorf("record tenant migration %05d_%s: %w", mig.Version, mig.Name, err)
			}
			return nil
		}); err != nil {
			return fail(fmt.Sprintf("tenant_migration_%05d", mig.Version), err)
		}
		if mig.Version > appliedVersion {
			appliedVersion = mig.Version
		}
		migrationsRun++
	}

	// Step 4: Seed default service categories idempotently inside SET LOCAL search_path.
	if err := WithSchemaTx(ctx, p.starter, schemaName, func(ctx context.Context, tx Tx) error {
		for _, cat := range p.categories {
			if err := tx.Exec(ctx, `
INSERT INTO service_categories (id, name, code, is_active)
VALUES ($1, $2, $3, TRUE)
ON CONFLICT DO NOTHING`, cat.ID, cat.Name, cat.Code); err != nil {
				return fmt.Errorf("seed service category %q: %w", cat.Code, err)
			}
		}
		return nil
	}); err != nil {
		return fail("seed_service_categories", err)
	}

	// Step 5: Grant least-privilege USAGE and DML permissions to app and worker roles.
	roles := []string{p.appRole}
	if p.workerRole != p.appRole {
		roles = append(roles, p.workerRole)
	}
	if err := withPlatformTx(ctx, p.starter, func(ctx context.Context, tx Tx) error {
		for _, role := range roles {
			stmts := []string{
				fmt.Sprintf(`GRANT USAGE ON SCHEMA "%s" TO "%s"`, schemaName, role),
				fmt.Sprintf(`GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA "%s" TO "%s"`, schemaName, role),
				fmt.Sprintf(`ALTER DEFAULT PRIVILEGES IN SCHEMA "%s" GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO "%s"`, schemaName, role),
			}
			for _, stmt := range stmts {
				if err := tx.Exec(ctx, stmt); err != nil {
					return fmt.Errorf("grant privileges on %s to %s: %w", schemaName, role, err)
				}
			}
		}
		return nil
	}); err != nil {
		return fail("grant_privileges", err)
	}

	// Step 6: Mark organization READY and provisioning run COMPLETED.
	if err := withPlatformTx(ctx, p.starter, func(ctx context.Context, tx Tx) error {
		if err := tx.Exec(ctx, `
UPDATE platform.organizations
SET provisioning_status = 'READY', schema_version = $1, updated_at = NOW()
WHERE id = $2`, appliedVersion, orgID); err != nil {
			return fmt.Errorf("mark organization READY: %w", err)
		}
		if err := tx.Exec(ctx, `
UPDATE platform.tenant_provisioning_runs
SET status = 'COMPLETED', applied_version = $1, completed_at = NOW()
WHERE id = $2`, appliedVersion, runID); err != nil {
			return fmt.Errorf("mark provisioning run COMPLETED: %w", err)
		}
		return nil
	}); err != nil {
		return fail("finalize_ready_state", err)
	}

	p.logger.Info("tenant provisioning completed",
		"run_id", runID,
		"organization_id", orgID,
		"schema_name", schemaName,
		"applied_version", appliedVersion,
		"migrations_run", migrationsRun,
	)

	return ProvisionResult{
		RunID:          runID,
		OrganizationID: orgID,
		SchemaName:     schemaName,
		AppliedVersion: appliedVersion,
		MigrationsRun:  migrationsRun,
		Status:         "READY",
	}, nil
}

// loadTenantAppliedVersions ensures the per-tenant schema_migrations ledger exists and returns applied versions.
func loadTenantAppliedVersions(ctx context.Context, starter TxStarter, schemaName string) (map[int]bool, error) {
	applied := make(map[int]bool)
	err := WithSchemaTx(ctx, starter, schemaName, func(ctx context.Context, tx Tx) error {
		if err := tx.Exec(ctx, `
CREATE TABLE IF NOT EXISTS schema_migrations (
    version INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
)`); err != nil {
			return fmt.Errorf("create tenant schema_migrations table: %w", err)
		}

		rows, err := tx.Query(ctx, `SELECT version FROM schema_migrations ORDER BY version ASC`)
		if err != nil {
			return fmt.Errorf("query tenant schema_migrations: %w", err)
		}
		defer rows.Close()

		for rows.Next() {
			var v int
			if err := rows.Scan(&v); err != nil {
				return fmt.Errorf("scan tenant schema_migrations version: %w", err)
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
