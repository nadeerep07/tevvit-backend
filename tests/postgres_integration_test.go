//go:build integration

package tests

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
	"github.com/tevvit/tevvit-backend/migrations"
)

const testDatabaseURLEnv = "TEVVIT_TEST_DATABASE_URL"

var (
	bootstrapOnce sync.Once
	bootstrapErr  error
)

// requireTestPostgres opens a live PostgreSQL pool configured with pgx/v5/stdlib simple_protocol
// (disabling cross-schema prepared statement caching per ADR-0007).
// It FAILS explicitly if TEVVIT_TEST_DATABASE_URL is unset so integration suites never pretend to pass.
func requireTestPostgres(t *testing.T, opts ...tenant.PoolOption) (*sql.DB, *tenant.SQLTxStarter, string) {
	t.Helper()

	dsn := strings.TrimSpace(os.Getenv(testDatabaseURLEnv))
	if dsn == "" {
		t.Fatalf("%s is not set; start local PostgreSQL (see docs/operations/POSTGRES_INTEGRATION_VERIFICATION.md) and export %s before running -tags=integration tests",
			testDatabaseURLEnv, testDatabaseURLEnv)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	db, err := tenant.OpenPostgresPool(ctx, dsn, opts...)
	if err != nil {
		t.Fatalf("open test PostgreSQL pool: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})

	starter, err := tenant.NewSQLTxStarter(db)
	if err != nil {
		t.Fatalf("create SQLTxStarter: %v", err)
	}

	ensureRolesAndPlatformBaseline(t, db, starter)
	return db, starter, dsn
}

// ensureRolesAndPlatformBaseline ensures least-privilege runtime roles (tevvit_app, tevvit_worker)
// and global platform migrations exist once per test binary invocation.
func ensureRolesAndPlatformBaseline(t *testing.T, db *sql.DB, starter tenant.TxStarter) {
	t.Helper()

	bootstrapOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		roleSQL := `
DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = 'tevvit_app') THEN
        CREATE ROLE tevvit_app LOGIN PASSWORD 'change_me_local_dev_only';
    END IF;
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = 'tevvit_worker') THEN
        CREATE ROLE tevvit_worker LOGIN PASSWORD 'change_me_local_worker_only';
    END IF;
END
$$;`
		if _, err := db.ExecContext(ctx, roleSQL); err != nil {
			bootstrapErr = fmt.Errorf("ensure runtime roles: %w", err)
			return
		}

		migrator, err := tenant.NewFleetMigrator(starter, tenant.FleetMigratorConfig{
			Logger: discardLogger(),
		})
		if err != nil {
			bootstrapErr = fmt.Errorf("create fleet migrator: %w", err)
			return
		}
		if _, err := migrator.MigratePlatform(ctx, false); err != nil {
			bootstrapErr = fmt.Errorf("bootstrap platform migrations: %w", err)
			return
		}
	})

	if bootstrapErr != nil {
		t.Fatalf("postgres integration bootstrap failed: %v", bootstrapErr)
	}
}

func discardLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(io.Discard, nil))
}

func testUUIDv7(t *testing.T) string {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("generate uuid entropy: %v", err)
	}
	ms := uint64(time.Now().UTC().UnixMilli())
	var ts [8]byte
	binary.BigEndian.PutUint64(ts[:], ms)
	copy(b[0:6], ts[2:8])
	b[6] = (b[6] & 0x0f) | 0x70
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func testHexSuffix(t *testing.T, nBytes int) string {
	t.Helper()
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("generate hex suffix: %v", err)
	}
	return hex.EncodeToString(buf)
}

type testOrg struct {
	ID         string
	Slug       string
	SchemaName string
}

// registerTestOrg inserts a fresh organization row in platform.organizations and registers
// cleanup to drop its tenant schema and delete its platform rows after the test completes.
func registerTestOrg(t *testing.T, db *sql.DB, refPrefix string) testOrg {
	t.Helper()

	schemaName, err := tenant.GenerateSchemaName()
	if err != nil {
		t.Fatalf("GenerateSchemaName: %v", err)
	}
	org := testOrg{
		ID:         testUUIDv7(t),
		Slug:       "integ-" + testHexSuffix(t, 6),
		SchemaName: schemaName,
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err = db.ExecContext(ctx, `
INSERT INTO platform.organizations (id, slug, schema_name, business_name, ref_prefix)
VALUES ($1, $2, $3, $4, $5)`,
		org.ID, org.Slug, org.SchemaName, "Integration Shop "+org.Slug, refPrefix)
	if err != nil {
		t.Fatalf("insert test organization %s: %v", org.ID, err)
	}

	registerOrgCleanup(t, db, org.ID, org.SchemaName)
	return org
}

func registerOrgCleanup(t *testing.T, db *sql.DB, orgID string, schemas ...string) {
	t.Helper()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for _, schema := range schemas {
			if tenant.ValidateSchemaName(schema) == nil {
				_, _ = db.ExecContext(ctx, fmt.Sprintf(`DROP SCHEMA IF EXISTS "%s" CASCADE`, schema))
			}
		}
		if orgID != "" {
			_, _ = db.ExecContext(ctx, `DELETE FROM platform.tenant_provisioning_runs WHERE organization_id = $1`, orgID)
			_, _ = db.ExecContext(ctx, `DELETE FROM platform.organizations WHERE id = $1`, orgID)
		}
	})
}

func provisionTestOrg(t *testing.T, db *sql.DB, starter tenant.TxStarter, refPrefix string, customMigs []migrations.Migration) (testOrg, tenant.ProvisionResult) {
	t.Helper()
	org := registerTestOrg(t, db, refPrefix)

	prov, err := tenant.NewProvisioner(starter, tenant.ProvisionerConfig{
		TenantMigrations: customMigs,
		Logger:           discardLogger(),
	})
	if err != nil {
		t.Fatalf("NewProvisioner: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	res, err := prov.Provision(ctx, tenant.ProvisionRequest{
		OrganizationID: org.ID,
		SchemaName:     org.SchemaName,
	})
	if err != nil {
		t.Fatalf("Provision(%s, %s): %v", org.ID, org.SchemaName, err)
	}
	return org, res
}

// -----------------------------------------------------------------------------
// Scenario 1: Platform migrations (idempotency + re-run safety)
// -----------------------------------------------------------------------------
func TestPG01_PlatformMigrationsIdempotency(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	ctx := context.Background()

	platMigs, err := migrations.Platform()
	if err != nil {
		t.Fatalf("load platform migrations: %v", err)
	}
	latest := migrations.LatestVersion(platMigs)

	migrator, err := tenant.NewFleetMigrator(starter, tenant.FleetMigratorConfig{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("NewFleetMigrator: %v", err)
	}

	// First run (may be no-op if already bootstrapped, must succeed cleanly).
	report1, err := migrator.MigratePlatform(ctx, false)
	if err != nil {
		t.Fatalf("first MigratePlatform failed: %v", err)
	}
	if report1.LatestVersion != latest {
		t.Fatalf("expected LatestVersion=%d, got %d", latest, report1.LatestVersion)
	}

	// Second run MUST be 100% idempotent with zero newly applied migrations.
	report2, err := migrator.MigratePlatform(ctx, false)
	if err != nil {
		t.Fatalf("second MigratePlatform failed: %v", err)
	}
	if len(report2.AppliedVersions) != 0 {
		t.Fatalf("expected 0 newly applied platform migrations on re-run, got %v", report2.AppliedVersions)
	}
	if len(report2.SkippedVersions) != len(platMigs) {
		t.Fatalf("expected %d skipped platform migrations, got %d", len(platMigs), len(report2.SkippedVersions))
	}

	// Verify platform ledger and core tables exist in real Postgres.
	var migCount int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM platform.schema_migrations`).Scan(&migCount); err != nil {
		t.Fatalf("query platform.schema_migrations: %v", err)
	}
	if migCount != len(platMigs) {
		t.Fatalf("expected %d rows in platform.schema_migrations, got %d", len(platMigs), migCount)
	}

	for _, table := range []string{"organizations", "users", "organization_memberships", "sessions", "tenant_provisioning_runs", "admin_product_tour_progress"} {
		var exists bool
		if err := db.QueryRowContext(ctx, `
SELECT EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = 'platform' AND table_name = $1
)`, table).Scan(&exists); err != nil {
			t.Fatalf("check platform.%s existence: %v", table, err)
		}
		if !exists {
			t.Fatalf("expected platform.%s table to exist", table)
		}
	}
}

// -----------------------------------------------------------------------------
// Scenario 2: Tenant migrations (migrations/tenant/*.sql)
// -----------------------------------------------------------------------------
func TestPG02_TenantMigrations(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	ctx := context.Background()

	tenantMigs, err := migrations.Tenant()
	if err != nil {
		t.Fatalf("load tenant migrations: %v", err)
	}

	org, res := provisionTestOrg(t, db, starter, "TMG", nil)
	if res.AppliedVersion != migrations.LatestVersion(tenantMigs) {
		t.Fatalf("expected AppliedVersion=%d, got %d", migrations.LatestVersion(tenantMigs), res.AppliedVersion)
	}
	if res.MigrationsRun != len(tenantMigs) {
		t.Fatalf("expected MigrationsRun=%d, got %d", len(tenantMigs), res.MigrationsRun)
	}

	expectedTables := []string{
		"schema_migrations",
		"reference_sequences",
		"customers",
		"service_categories",
		"work_orders",
		"quotations",
		"payments",
		"product_tour_progress",
	}
	for _, tbl := range expectedTables {
		var exists bool
		if err := db.QueryRowContext(ctx, `
SELECT EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = $1 AND table_name = $2
)`, org.SchemaName, tbl).Scan(&exists); err != nil {
			t.Fatalf("check table %s.%s: %v", org.SchemaName, tbl, err)
		}
		if !exists {
			t.Fatalf("expected table %s.%s to exist after tenant migrations", org.SchemaName, tbl)
		}
	}

	tCtx, err := tenant.WithInfo(ctx, tenant.Info{OrganizationID: org.ID, SchemaName: org.SchemaName})
	if err != nil {
		t.Fatalf("WithInfo: %v", err)
	}
	var recorded int
	if err := tenant.WithTenantTx(tCtx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&recorded)
	}); err != nil {
		t.Fatalf("count tenant schema_migrations: %v", err)
	}
	if recorded != len(tenantMigs) {
		t.Fatalf("expected %d tenant migrations recorded, got %d", len(tenantMigs), recorded)
	}
}

// -----------------------------------------------------------------------------
// Scenario 3: Organization schema creation (CREATE SCHEMA, immutable tenant_<hex>)
// -----------------------------------------------------------------------------
func TestPG03_OrganizationSchemaCreation(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	ctx := context.Background()

	// Verify auto-generated schema name path inside Provisioner.
	org := registerTestOrg(t, db, "ORG")
	prov, err := tenant.NewProvisioner(starter, tenant.ProvisionerConfig{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("NewProvisioner: %v", err)
	}

	res, err := prov.Provision(ctx, tenant.ProvisionRequest{
		OrganizationID: org.ID,
		SchemaName:     "", // force immutable tenant_<hex> auto-generation
	})
	if err != nil {
		t.Fatalf("Provision with auto-generated schema failed: %v", err)
	}
	registerOrgCleanup(t, db, "", res.SchemaName)

	if err := tenant.ValidateSchemaName(res.SchemaName); err != nil {
		t.Fatalf("auto-generated schema %q failed strict validation: %v", res.SchemaName, err)
	}

	var schemaExists bool
	if err := db.QueryRowContext(ctx, `
SELECT EXISTS (
    SELECT 1 FROM information_schema.schemata WHERE schema_name = $1
)`, res.SchemaName).Scan(&schemaExists); err != nil {
		t.Fatalf("query information_schema.schemata: %v", err)
	}
	if !schemaExists {
		t.Fatalf("expected schema %q to exist in PostgreSQL", res.SchemaName)
	}

	var status string
	var version int
	if err := db.QueryRowContext(ctx, `
SELECT provisioning_status, schema_version
FROM platform.organizations
WHERE id = $1`, org.ID).Scan(&status, &version); err != nil {
		t.Fatalf("query platform.organizations: %v", err)
	}
	if status != "READY" || version != res.AppliedVersion {
		t.Fatalf("expected READY/v%d, got %s/v%d", res.AppliedVersion, status, version)
	}

	// Verify invalid schema names are strictly rejected before touching Postgres.
	for _, bad := range []string{"public", "platform", "tenant_DROP;", "shop_acme", "TENANT_12345678"} {
		if _, err := prov.Provision(ctx, tenant.ProvisionRequest{
			OrganizationID: org.ID,
			SchemaName:     bad,
		}); !errors.Is(err, tenant.ErrInvalidSchemaName) {
			t.Fatalf("expected ErrInvalidSchemaName for %q, got %v", bad, err)
		}
	}
}

// -----------------------------------------------------------------------------
// Scenario 4: Default data seeding (service_categories seeded idempotently)
// -----------------------------------------------------------------------------
func TestPG04_DefaultDataSeeding(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	ctx := context.Background()

	org, _ := provisionTestOrg(t, db, starter, "SED", nil)
	tCtx, err := tenant.WithInfo(ctx, tenant.Info{OrganizationID: org.ID, SchemaName: org.SchemaName})
	if err != nil {
		t.Fatalf("WithInfo: %v", err)
	}

	checkCategories := func() map[string]bool {
		codes := make(map[string]bool)
		if err := tenant.WithTenantTx(tCtx, starter, func(ctx context.Context, tx tenant.Tx) error {
			rows, err := tx.Query(ctx, `SELECT code, is_active FROM service_categories ORDER BY code`)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var code string
				var active bool
				if err := rows.Scan(&code, &active); err != nil {
					return err
				}
				codes[code] = active
			}
			return rows.Err()
		}); err != nil {
			t.Fatalf("query service_categories: %v", err)
		}
		return codes
	}

	defaults := tenant.DefaultServiceCategories()
	got := checkCategories()
	if len(got) != len(defaults) {
		t.Fatalf("expected %d seeded categories, got %d (%v)", len(defaults), len(got), got)
	}
	for _, cat := range defaults {
		if !got[cat.Code] {
			t.Fatalf("expected default category %q to be seeded and active", cat.Code)
		}
	}

	// Re-run provisioning to confirm ON CONFLICT DO NOTHING idempotency.
	prov, err := tenant.NewProvisioner(starter, tenant.ProvisionerConfig{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("NewProvisioner: %v", err)
	}
	if _, err := prov.Provision(ctx, tenant.ProvisionRequest{
		OrganizationID: org.ID,
		SchemaName:     org.SchemaName,
	}); err != nil {
		t.Fatalf("re-provision for seeding idempotency failed: %v", err)
	}

	gotAfter := checkCategories()
	if len(gotAfter) != len(defaults) {
		t.Fatalf("expected %d categories after re-provisioning, got %d", len(defaults), len(gotAfter))
	}
}

// -----------------------------------------------------------------------------
// Scenario 5: Tenant provisioning retries
// -----------------------------------------------------------------------------
func TestPG05_TenantProvisioningRetries(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	ctx := context.Background()

	tenantMigs, err := migrations.Tenant()
	if err != nil {
		t.Fatalf("load tenant migrations: %v", err)
	}

	org := registerTestOrg(t, db, "RTY")
	prov, err := tenant.NewProvisioner(starter, tenant.ProvisionerConfig{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("NewProvisioner: %v", err)
	}

	// First run applies all tenant migrations.
	res1, err := prov.Provision(ctx, tenant.ProvisionRequest{
		OrganizationID: org.ID,
		SchemaName:     org.SchemaName,
	})
	if err != nil {
		t.Fatalf("first Provision failed: %v", err)
	}
	if res1.MigrationsRun != len(tenantMigs) || res1.Status != "READY" {
		t.Fatalf("unexpected first provision result: %+v", res1)
	}

	// Retry on already-provisioned org must succeed idempotently with 0 migrations executed.
	res2, err := prov.Provision(ctx, tenant.ProvisionRequest{
		OrganizationID: org.ID,
		SchemaName:     org.SchemaName,
	})
	if err != nil {
		t.Fatalf("retry Provision failed: %v", err)
	}
	if res2.MigrationsRun != 0 || res2.AppliedVersion != res1.AppliedVersion || res2.Status != "READY" {
		t.Fatalf("unexpected retry provision result: %+v", res2)
	}

	var completedRuns int
	if err := db.QueryRowContext(ctx, `
SELECT COUNT(*) FROM platform.tenant_provisioning_runs
WHERE organization_id = $1 AND status = 'COMPLETED'`, org.ID).Scan(&completedRuns); err != nil {
		t.Fatalf("count provisioning runs: %v", err)
	}
	if completedRuns != 2 {
		t.Fatalf("expected 2 COMPLETED provisioning runs, got %d", completedRuns)
	}
}

// -----------------------------------------------------------------------------
// Scenario 6: Failed provisioning recovery
// -----------------------------------------------------------------------------
func TestPG06_FailedProvisioningRecovery(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	ctx := context.Background()

	tenantMigs, err := migrations.Tenant()
	if err != nil {
		t.Fatalf("load tenant migrations: %v", err)
	}
	brokenMigs := append(append([]migrations.Migration{}, tenantMigs...), migrations.Migration{
		Version:  999,
		Name:     "intentional_syntax_failure",
		Filename: "00999_intentional_syntax_failure.sql",
		UpSQL:    "CREATE TABLE (BROKEN SQL SYNTAX;",
	})

	org := registerTestOrg(t, db, "RCV")

	brokenProv, err := tenant.NewProvisioner(starter, tenant.ProvisionerConfig{
		TenantMigrations: brokenMigs,
		Logger:           discardLogger(),
	})
	if err != nil {
		t.Fatalf("NewProvisioner(broken): %v", err)
	}

	// Step 1: Trigger mid-run failure.
	failRes, err := brokenProv.Provision(ctx, tenant.ProvisionRequest{
		OrganizationID: org.ID,
		SchemaName:     org.SchemaName,
	})
	if err == nil {
		t.Fatal("expected broken provisioning run to fail")
	}
	if failRes.Status != "FAILED" {
		t.Fatalf("expected FAILED result status, got %q", failRes.Status)
	}

	var orgStatus string
	if err := db.QueryRowContext(ctx, `SELECT provisioning_status FROM platform.organizations WHERE id = $1`, org.ID).Scan(&orgStatus); err != nil {
		t.Fatalf("query org status after failure: %v", err)
	}
	if orgStatus != "FAILED" {
		t.Fatalf("expected platform.organizations.provisioning_status='FAILED', got %q", orgStatus)
	}

	var runStatus, errMsg string
	if err := db.QueryRowContext(ctx, `
SELECT status, COALESCE(error_message, '')
FROM platform.tenant_provisioning_runs
WHERE id = $1`, failRes.RunID).Scan(&runStatus, &errMsg); err != nil {
		t.Fatalf("query failed provisioning run: %v", err)
	}
	if runStatus != "FAILED" || errMsg == "" {
		t.Fatalf("expected FAILED run with non-empty error_message, got status=%q errMsg=%q", runStatus, errMsg)
	}

	// Step 2: Recover cleanly with valid embedded migrations.
	goodProv, err := tenant.NewProvisioner(starter, tenant.ProvisionerConfig{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("NewProvisioner(good): %v", err)
	}

	recRes, err := goodProv.Provision(ctx, tenant.ProvisionRequest{
		OrganizationID: org.ID,
		SchemaName:     org.SchemaName,
	})
	if err != nil {
		t.Fatalf("recovery Provision failed: %v", err)
	}
	if recRes.Status != "READY" || recRes.AppliedVersion != migrations.LatestVersion(tenantMigs) {
		t.Fatalf("unexpected recovery result: %+v", recRes)
	}

	var recoveredVersion int
	if err := db.QueryRowContext(ctx, `
SELECT provisioning_status, schema_version
FROM platform.organizations
WHERE id = $1`, org.ID).Scan(&orgStatus, &recoveredVersion); err != nil {
		t.Fatalf("query recovered org: %v", err)
	}
	if orgStatus != "READY" || recoveredVersion != migrations.LatestVersion(tenantMigs) {
		t.Fatalf("expected READY/v%d after recovery, got %s/v%d", migrations.LatestVersion(tenantMigs), orgStatus, recoveredVersion)
	}
}

// -----------------------------------------------------------------------------
// Scenario 7: Concurrent organization provisioning
// -----------------------------------------------------------------------------
func TestPG07_ConcurrentOrganizationProvisioning(t *testing.T) {
	db, starter, _ := requireTestPostgres(t, tenant.WithMaxOpenConns(12), tenant.WithMaxIdleConns(6))
	ctx := context.Background()

	const orgCount = 6
	orgs := make([]testOrg, orgCount)
	for i := 0; i < orgCount; i++ {
		orgs[i] = registerTestOrg(t, db, fmt.Sprintf("C%02d", i))
	}

	prov, err := tenant.NewProvisioner(starter, tenant.ProvisionerConfig{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("NewProvisioner: %v", err)
	}

	var wg sync.WaitGroup
	errCh := make(chan error, orgCount)
	results := make([]tenant.ProvisionResult, orgCount)

	for i := 0; i < orgCount; i++ {
		idx := i
		org := orgs[idx]
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := prov.Provision(ctx, tenant.ProvisionRequest{
				OrganizationID: org.ID,
				SchemaName:     org.SchemaName,
			})
			if err != nil {
				errCh <- fmt.Errorf("org %d (%s): %w", idx, org.SchemaName, err)
				return
			}
			results[idx] = res
		}()
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent provisioning failed: %v", err)
	}

	seenSchemas := make(map[string]bool, orgCount)
	for i, res := range results {
		if res.Status != "READY" {
			t.Fatalf("org %d expected READY, got %q", i, res.Status)
		}
		if seenSchemas[res.SchemaName] {
			t.Fatalf("duplicate schema collision detected: %q", res.SchemaName)
		}
		seenSchemas[res.SchemaName] = true
	}
}

// -----------------------------------------------------------------------------
// Scenario 8: Concurrent reference sequence generation (50 goroutines -> 50 contiguous IDs)
// -----------------------------------------------------------------------------
func TestPG08_ConcurrentReferenceSequenceGeneration(t *testing.T) {
	db, starter, _ := requireTestPostgres(t, tenant.WithMaxOpenConns(16), tenant.WithMaxIdleConns(8))
	ctx := context.Background()

	org, _ := provisionTestOrg(t, db, starter, "SEQ", nil)
	tCtx, err := tenant.WithInfo(ctx, tenant.Info{OrganizationID: org.ID, SchemaName: org.SchemaName})
	if err != nil {
		t.Fatalf("WithInfo: %v", err)
	}

	fixedClock := func() time.Time { return time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC) }
	gen := tenant.NewReferenceSequenceGeneratorWithClock(fixedClock)
	format := tenant.ReferenceFormat{Prefix: "TEV", Padding: 6, IncludeYear: true}

	const goroutines = 50
	var wg sync.WaitGroup
	idCh := make(chan string, goroutines)
	errCh := make(chan error, goroutines)

	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var refID string
			err := tenant.WithTenantTx(tCtx, starter, func(ctx context.Context, tx tenant.Tx) error {
				var genErr error
				refID, genErr = gen.NextReferenceID(ctx, tx, "WORK_ORDER", format)
				return genErr
			})
			if err != nil {
				errCh <- err
				return
			}
			idCh <- refID
		}()
	}

	wg.Wait()
	close(errCh)
	close(idCh)

	for err := range errCh {
		t.Fatalf("concurrent reference sequence generation failed: %v", err)
	}

	ids := make([]string, 0, goroutines)
	seen := make(map[string]bool, goroutines)
	for id := range idCh {
		if seen[id] {
			t.Fatalf("duplicate reference ID generated: %q", id)
		}
		seen[id] = true
		ids = append(ids, id)
	}
	sort.Strings(ids)

	if len(ids) != goroutines {
		t.Fatalf("expected %d unique IDs, got %d", goroutines, len(ids))
	}
	for i := 0; i < goroutines; i++ {
		want := fmt.Sprintf("TEV-2026-%06d", i+1)
		if ids[i] != want {
			t.Fatalf("sequence gap/mismatch at index %d: got %q, want %q", i, ids[i], want)
		}
	}
}

// -----------------------------------------------------------------------------
// Scenario 9: Transaction rollback (zero rows persisted, search_path unpolluted)
// -----------------------------------------------------------------------------
func TestPG09_TransactionRollback(t *testing.T) {
	db, starter, _ := requireTestPostgres(t, tenant.WithMaxOpenConns(1), tenant.WithMaxIdleConns(1))
	ctx := context.Background()

	org, _ := provisionTestOrg(t, db, starter, "RBK", nil)
	tCtx, err := tenant.WithInfo(ctx, tenant.Info{OrganizationID: org.ID, SchemaName: org.SchemaName})
	if err != nil {
		t.Fatalf("WithInfo: %v", err)
	}

	customerID := testUUIDv7(t)
	sentinelErr := errors.New("intentional rollback trigger")

	err = tenant.WithTenantTx(tCtx, starter, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.Exec(ctx, `
INSERT INTO customers (id, full_name, phone_e164)
VALUES ($1, $2, $3)`, customerID, "Rolled Back Customer", "+971500000001"); err != nil {
			return err
		}
		return sentinelErr
	})
	if !errors.Is(err, sentinelErr) {
		t.Fatalf("expected sentinelErr, got %v", err)
	}

	// Verify 0 rows were persisted.
	var count int
	if err := tenant.WithTenantTx(tCtx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `SELECT COUNT(*) FROM customers WHERE id = $1`, customerID).Scan(&count)
	}); err != nil {
		t.Fatalf("query customers after rollback: %v", err)
	}
	if count != 0 {
		t.Fatalf("expected 0 rows after rollback, found %d", count)
	}

	// Verify search_path on the reused single connection was NOT polluted.
	var sp string
	if err := db.QueryRowContext(ctx, `SELECT current_setting('search_path')`).Scan(&sp); err != nil {
		t.Fatalf("read current_setting('search_path'): %v", err)
	}
	if strings.Contains(sp, org.SchemaName) {
		t.Fatalf("search_path leaked tenant schema %q after rollback: %q", org.SchemaName, sp)
	}
}

// -----------------------------------------------------------------------------
// Scenario 10: Tenant schema isolation
// -----------------------------------------------------------------------------
func TestPG10_TenantSchemaIsolation(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	ctx := context.Background()

	orgA, _ := provisionTestOrg(t, db, starter, "ISA", nil)
	orgB, _ := provisionTestOrg(t, db, starter, "ISB", nil)

	ctxA, err := tenant.WithInfo(ctx, tenant.Info{OrganizationID: orgA.ID, SchemaName: orgA.SchemaName})
	if err != nil {
		t.Fatalf("WithInfo A: %v", err)
	}
	ctxB, err := tenant.WithInfo(ctx, tenant.Info{OrganizationID: orgB.ID, SchemaName: orgB.SchemaName})
	if err != nil {
		t.Fatalf("WithInfo B: %v", err)
	}

	custID := testUUIDv7(t)
	woID := testUUIDv7(t)
	createdBy := testUUIDv7(t)
	catID := tenant.DefaultServiceCategories()[0].ID

	if err := tenant.WithTenantTx(ctxA, starter, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.Exec(ctx, `INSERT INTO customers (id, full_name, phone_e164) VALUES ($1, $2, $3)`,
			custID, "Tenant A Customer", "+971501111111"); err != nil {
			return err
		}
		return tx.Exec(ctx, `
INSERT INTO work_orders (id, reference_id, customer_id, category_id, item_name, reported_issue, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			woID, "ISA-000001", custID, catID, "iPhone 16 Pro", "Cracked screen", createdBy)
	}); err != nil {
		t.Fatalf("insert into Tenant A: %v", err)
	}

	var itemA string
	if err := tenant.WithTenantTx(ctxA, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `SELECT item_name FROM work_orders WHERE id = $1`, woID).Scan(&itemA)
	}); err != nil {
		t.Fatalf("read back from Tenant A: %v", err)
	}
	if itemA != "iPhone 16 Pro" {
		t.Fatalf("unexpected item in Tenant A: %q", itemA)
	}

	// Tenant B must see 0 customers and 0 work orders.
	var custCountB, woCountB int
	if err := tenant.WithTenantTx(ctxB, starter, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM customers`).Scan(&custCountB); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `SELECT COUNT(*) FROM work_orders`).Scan(&woCountB)
	}); err != nil {
		t.Fatalf("count rows in Tenant B: %v", err)
	}
	if custCountB != 0 || woCountB != 0 {
		t.Fatalf("tenant isolation violation: Tenant B saw customers=%d work_orders=%d", custCountB, woCountB)
	}
}

// -----------------------------------------------------------------------------
// Scenario 11: Transaction-local search_path (resets after COMMIT & ROLLBACK on same connection)
// -----------------------------------------------------------------------------
func TestPG11_TransactionLocalSearchPathReset(t *testing.T) {
	// Force a single pooled connection so every transaction reuses the exact same Postgres backend PID.
	db, starter, _ := requireTestPostgres(t, tenant.WithMaxOpenConns(1), tenant.WithMaxIdleConns(1))
	ctx := context.Background()

	org, _ := provisionTestOrg(t, db, starter, "LSP", nil)
	tCtx, err := tenant.WithInfo(ctx, tenant.Info{OrganizationID: org.ID, SchemaName: org.SchemaName})
	if err != nil {
		t.Fatalf("WithInfo: %v", err)
	}

	var basePID int
	var baseSearchPath string
	if err := db.QueryRowContext(ctx, `SELECT pg_backend_pid(), current_setting('search_path')`).Scan(&basePID, &baseSearchPath); err != nil {
		t.Fatalf("read baseline backend pid & search_path: %v", err)
	}

	// 1. Inside COMMITTED WithTenantTx, search_path must include org.SchemaName.
	var inTxPID int
	var inTxSearchPath string
	if err := tenant.WithTenantTx(tCtx, starter, func(ctx context.Context, tx tenant.Tx) error {
		return tx.QueryRow(ctx, `SELECT pg_backend_pid(), current_setting('search_path')`).Scan(&inTxPID, &inTxSearchPath)
	}); err != nil {
		t.Fatalf("WithTenantTx commit check: %v", err)
	}
	if inTxPID != basePID {
		t.Fatalf("expected same pooled backend PID %d, got %d", basePID, inTxPID)
	}
	if !strings.Contains(inTxSearchPath, org.SchemaName) {
		t.Fatalf("expected search_path inside WithTenantTx to contain %q, got %q", org.SchemaName, inTxSearchPath)
	}

	// After COMMIT, search_path on the exact same backend PID MUST reset.
	var afterCommitPID int
	var afterCommitPath string
	if err := db.QueryRowContext(ctx, `SELECT pg_backend_pid(), current_setting('search_path')`).Scan(&afterCommitPID, &afterCommitPath); err != nil {
		t.Fatalf("read post-commit search_path: %v", err)
	}
	if afterCommitPID != basePID {
		t.Fatalf("expected same pooled backend PID %d after commit, got %d", basePID, afterCommitPID)
	}
	if strings.Contains(afterCommitPath, org.SchemaName) {
		t.Fatalf("SET LOCAL search_path leaked after COMMIT on PID %d: %q", afterCommitPID, afterCommitPath)
	}

	// 2. Inside ROLLED BACK WithTenantTx, search_path MUST also reset.
	rbErr := errors.New("force rollback")
	_ = tenant.WithTenantTx(tCtx, starter, func(ctx context.Context, tx tenant.Tx) error {
		var sp string
		if err := tx.QueryRow(ctx, `SELECT current_setting('search_path')`).Scan(&sp); err != nil {
			return err
		}
		if !strings.Contains(sp, org.SchemaName) {
			return fmt.Errorf("expected %q in search_path, got %q", org.SchemaName, sp)
		}
		return rbErr
	})

	var afterRollbackPID int
	var afterRollbackPath string
	if err := db.QueryRowContext(ctx, `SELECT pg_backend_pid(), current_setting('search_path')`).Scan(&afterRollbackPID, &afterRollbackPath); err != nil {
		t.Fatalf("read post-rollback search_path: %v", err)
	}
	if afterRollbackPID != basePID {
		t.Fatalf("expected same pooled backend PID %d after rollback, got %d", basePID, afterRollbackPID)
	}
	if strings.Contains(afterRollbackPath, org.SchemaName) {
		t.Fatalf("SET LOCAL search_path leaked after ROLLBACK on PID %d: %q", afterRollbackPID, afterRollbackPath)
	}
}

// -----------------------------------------------------------------------------
// Scenario 12: Connection pool reuse stress (MaxOpenConns = 2, 36 goroutines, 3 tenants)
// -----------------------------------------------------------------------------
func TestPG12_ConnectionPoolReuseStress(t *testing.T) {
	adminDB, adminStarter, dsn := requireTestPostgres(t)
	ctx := context.Background()

	orgs := []testOrg{
		func() testOrg { o, _ := provisionTestOrg(t, adminDB, adminStarter, "PA1", nil); return o }(),
		func() testOrg { o, _ := provisionTestOrg(t, adminDB, adminStarter, "PB2", nil); return o }(),
		func() testOrg { o, _ := provisionTestOrg(t, adminDB, adminStarter, "PC3", nil); return o }(),
	}

	// Constrained pool forcing aggressive connection reuse across 3 tenants.
	stressDB, err := tenant.OpenPostgresPool(ctx, dsn, tenant.WithMaxOpenConns(2), tenant.WithMaxIdleConns(2))
	if err != nil {
		t.Fatalf("open constrained stress pool: %v", err)
	}
	defer stressDB.Close()

	stressStarter, err := tenant.NewSQLTxStarter(stressDB)
	if err != nil {
		t.Fatalf("NewSQLTxStarter(stressDB): %v", err)
	}

	const goroutines = 36
	const iterations = 5

	var wg sync.WaitGroup
	errCh := make(chan error, goroutines*iterations)

	for g := 0; g < goroutines; g++ {
		own := orgs[g%len(orgs)]
		other := orgs[(g+1)%len(orgs)]
		workerID := g

		wg.Add(1)
		go func() {
			defer wg.Done()

			ownCtx, err := tenant.WithInfo(ctx, tenant.Info{OrganizationID: own.ID, SchemaName: own.SchemaName})
			if err != nil {
				errCh <- err
				return
			}
			otherCtx, err := tenant.WithInfo(ctx, tenant.Info{OrganizationID: other.ID, SchemaName: other.SchemaName})
			if err != nil {
				errCh <- err
				return
			}

			for i := 0; i < iterations; i++ {
				custID := testUUIDv7(t)
				expectedName := fmt.Sprintf("owner:%s:g%d:i%d", own.SchemaName, workerID, i)

				// Write and verify within own tenant schema.
				if err := tenant.WithTenantTx(ownCtx, stressStarter, func(ctx context.Context, tx tenant.Tx) error {
					if err := tx.Exec(ctx, `INSERT INTO customers (id, full_name, phone_e164) VALUES ($1, $2, $3)`,
						custID, expectedName, "+971502222222"); err != nil {
						return err
					}
					var got string
					if err := tx.QueryRow(ctx, `SELECT full_name FROM customers WHERE id = $1`, custID).Scan(&got); err != nil {
						return err
					}
					if got != expectedName {
						return fmt.Errorf("pool leakage: got %q, want %q", got, expectedName)
					}
					return nil
				}); err != nil {
					errCh <- err
					return
				}

				// Verify invisible in sibling tenant on the same constrained 2-conn pool.
				if err := tenant.WithTenantTx(otherCtx, stressStarter, func(ctx context.Context, tx tenant.Tx) error {
					var leaked string
					scanErr := tx.QueryRow(ctx, `SELECT full_name FROM customers WHERE id = $1`, custID).Scan(&leaked)
					if !errors.Is(scanErr, sql.ErrNoRows) {
						return fmt.Errorf("cross-tenant pool leakage! %s saw %s's customer %s (val=%q, err=%v)",
							other.SchemaName, own.SchemaName, custID, leaked, scanErr)
					}
					return nil
				}); err != nil {
					errCh <- err
					return
				}
			}
		}()
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("connection pool reuse stress violation: %v", err)
	}
}

// -----------------------------------------------------------------------------
// Scenario 13: Cross-tenant access attempts
// -----------------------------------------------------------------------------
func TestPG13_CrossTenantAccessAttempts(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	ctx := context.Background()

	orgA, _ := provisionTestOrg(t, db, starter, "XTA", nil)
	orgB, _ := provisionTestOrg(t, db, starter, "XTB", nil)

	ctxA, err := tenant.WithInfo(ctx, tenant.Info{OrganizationID: orgA.ID, SchemaName: orgA.SchemaName})
	if err != nil {
		t.Fatalf("WithInfo A: %v", err)
	}
	ctxB, err := tenant.WithInfo(ctx, tenant.Info{OrganizationID: orgB.ID, SchemaName: orgB.SchemaName})
	if err != nil {
		t.Fatalf("WithInfo B: %v", err)
	}

	custID := testUUIDv7(t)
	woID := testUUIDv7(t)
	createdBy := testUUIDv7(t)
	catID := tenant.DefaultServiceCategories()[0].ID

	if err := tenant.WithTenantTx(ctxA, starter, func(ctx context.Context, tx tenant.Tx) error {
		if err := tx.Exec(ctx, `INSERT INTO customers (id, full_name, phone_e164) VALUES ($1, $2, $3)`,
			custID, "Confidential Client A", "+971503333333"); err != nil {
			return err
		}
		return tx.Exec(ctx, `
INSERT INTO work_orders (id, reference_id, customer_id, category_id, item_name, reported_issue, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			woID, "XTA-000001", custID, catID, "MacBook Pro M4", "Logic board short", createdBy)
	}); err != nil {
		t.Fatalf("seed Tenant A work order: %v", err)
	}

	// Querying Tenant A's exact UUID from Tenant B's WithTenantTx MUST return sql.ErrNoRows.
	if err := tenant.WithTenantTx(ctxB, starter, func(ctx context.Context, tx tenant.Tx) error {
		var refID string
		scanErr := tx.QueryRow(ctx, `SELECT reference_id FROM work_orders WHERE id = $1`, woID).Scan(&refID)
		if !errors.Is(scanErr, sql.ErrNoRows) {
			return fmt.Errorf("expected sql.ErrNoRows for cross-tenant UUID lookup, got ref=%q err=%v", refID, scanErr)
		}
		return nil
	}); err != nil {
		t.Fatalf("cross-tenant lookup assertion failed: %v", err)
	}

	// Invalid schema names must be rejected before BeginTx.
	for _, badSchema := range []string{"public", "platform", "pg_catalog", "tenant_a81f02c9; DROP SCHEMA platform;", "../tenant_a81f02c9"} {
		err := tenant.WithSchemaTx(ctx, starter, badSchema, func(_ context.Context, _ tenant.Tx) error {
			t.Fatalf("callback must never execute for invalid schema %q", badSchema)
			return nil
		})
		if !errors.Is(err, tenant.ErrInvalidSchemaName) {
			t.Fatalf("expected ErrInvalidSchemaName for %q, got %v", badSchema, err)
		}
	}

	// Missing tenant context must be rejected.
	if err := tenant.WithTenantTx(context.Background(), starter, func(_ context.Context, _ tenant.Tx) error {
		t.Fatal("callback must never execute without verified tenant context")
		return nil
	}); !errors.Is(err, tenant.ErrMissingTenantContext) {
		t.Fatalf("expected ErrMissingTenantContext, got %v", err)
	}
}

// -----------------------------------------------------------------------------
// Scenario 14: Database role permissions (tevvit_app & tevvit_worker USAGE + DML, no DDL/DROP)
// -----------------------------------------------------------------------------
func TestPG14_DatabaseRolePermissions(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	ctx := context.Background()

	org, _ := provisionTestOrg(t, db, starter, "RLE", nil)

	for _, role := range []string{tenant.DefaultAppRole, tenant.DefaultWorkerRole} {
		role := role
		t.Run(role, func(t *testing.T) {
			// 1. Check schema privileges via PostgreSQL catalog functions.
			var hasUsage, hasCreate bool
			if err := db.QueryRowContext(ctx, `
SELECT has_schema_privilege($1, $2, 'USAGE'),
       has_schema_privilege($1, $2, 'CREATE')`, role, org.SchemaName).Scan(&hasUsage, &hasCreate); err != nil {
				t.Fatalf("check schema privileges for %s: %v", role, err)
			}
			if !hasUsage {
				t.Fatalf("expected role %s to have USAGE on %s", role, org.SchemaName)
			}
			if hasCreate {
				t.Fatalf("security violation: role %s must NOT have CREATE on %s", role, org.SchemaName)
			}

			// 2. Check table DML privileges on tenant tables.
			for _, tbl := range []string{"customers", "service_categories", "work_orders", "reference_sequences"} {
				qualified := fmt.Sprintf(`"%s"."%s"`, org.SchemaName, tbl)
				var canDML bool
				if err := db.QueryRowContext(ctx, `
SELECT has_table_privilege($1, $2, 'SELECT')
   AND has_table_privilege($1, $2, 'INSERT')
   AND has_table_privilege($1, $2, 'UPDATE')
   AND has_table_privilege($1, $2, 'DELETE')`, role, qualified).Scan(&canDML); err != nil {
					t.Fatalf("check DML privileges for %s on %s: %v", role, qualified, err)
				}
				if !canDML {
					t.Fatalf("expected role %s to have SELECT/INSERT/UPDATE/DELETE on %s", role, qualified)
				}
			}

			// 3. Execute real DML under SET LOCAL ROLE <role> + SET LOCAL search_path.
			custID := testUUIDv7(t)
			tx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatalf("begin role DML tx: %v", err)
			}
			setPathSQL, err := tenant.BuildSetLocalSearchPathSQL(org.SchemaName)
			if err != nil {
				_ = tx.Rollback()
				t.Fatalf("BuildSetLocalSearchPathSQL: %v", err)
			}
			if _, err := tx.ExecContext(ctx, fmt.Sprintf(`SET LOCAL ROLE "%s"`, role)); err != nil {
				_ = tx.Rollback()
				t.Fatalf("SET LOCAL ROLE %s: %v", role, err)
			}
			if _, err := tx.ExecContext(ctx, setPathSQL); err != nil {
				_ = tx.Rollback()
				t.Fatalf("SET LOCAL search_path under %s: %v", role, err)
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO customers (id, full_name, phone_e164) VALUES ($1, $2, $3)`,
				custID, "Role DML Test "+role, "+971504444444"); err != nil {
				_ = tx.Rollback()
				t.Fatalf("role %s INSERT failed: %v", role, err)
			}
			if _, err := tx.ExecContext(ctx, `UPDATE customers SET full_name = $1 WHERE id = $2`,
				"Updated "+role, custID); err != nil {
				_ = tx.Rollback()
				t.Fatalf("role %s UPDATE failed: %v", role, err)
			}
			var gotName string
			if err := tx.QueryRowContext(ctx, `SELECT full_name FROM customers WHERE id = $1`, custID).Scan(&gotName); err != nil {
				_ = tx.Rollback()
				t.Fatalf("role %s SELECT failed: %v", role, err)
			}
			if gotName != "Updated "+role {
				_ = tx.Rollback()
				t.Fatalf("role %s SELECT mismatch: got %q", role, gotName)
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM customers WHERE id = $1`, custID); err != nil {
				_ = tx.Rollback()
				t.Fatalf("role %s DELETE failed: %v", role, err)
			}
			if err := tx.Commit(); err != nil {
				t.Fatalf("commit role %s DML tx: %v", role, err)
			}

			// 4. Verify role CANNOT create tables (DDL) in the tenant schema.
			ddlTx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatalf("begin role DDL denial tx: %v", err)
			}
			if _, err := ddlTx.ExecContext(ctx, fmt.Sprintf(`SET LOCAL ROLE "%s"`, role)); err != nil {
				_ = ddlTx.Rollback()
				t.Fatalf("SET LOCAL ROLE %s: %v", role, err)
			}
			_, ddlErr := ddlTx.ExecContext(ctx, fmt.Sprintf(`CREATE TABLE "%s".forbidden_ddl_check (id INT)`, org.SchemaName))
			_ = ddlTx.Rollback()
			if ddlErr == nil {
				t.Fatalf("security violation: role %s was allowed to CREATE TABLE in %s", role, org.SchemaName)
			}

			// 5. Verify role CANNOT DROP the tenant schema.
			dropTx, err := db.BeginTx(ctx, nil)
			if err != nil {
				t.Fatalf("begin role DROP denial tx: %v", err)
			}
			if _, err := dropTx.ExecContext(ctx, fmt.Sprintf(`SET LOCAL ROLE "%s"`, role)); err != nil {
				_ = dropTx.Rollback()
				t.Fatalf("SET LOCAL ROLE %s: %v", role, err)
			}
			_, dropErr := dropTx.ExecContext(ctx, fmt.Sprintf(`DROP SCHEMA "%s" CASCADE`, org.SchemaName))
			_ = dropTx.Rollback()
			if dropErr == nil {
				t.Fatalf("security violation: role %s was allowed to DROP SCHEMA %s", role, org.SchemaName)
			}
		})
	}
}

// -----------------------------------------------------------------------------
// Scenario 15: Fleet migration (MigrateAll across multiple tenants updating schema_version)
// -----------------------------------------------------------------------------
func TestPG15_FleetMigration(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	ctx := context.Background()

	tenantMigs, err := migrations.Tenant()
	if err != nil {
		t.Fatalf("load tenant migrations: %v", err)
	}
	if len(tenantMigs) < 2 {
		t.Fatalf("expected at least 2 tenant migrations to verify fleet upgrade, got %d", len(tenantMigs))
	}
	latest := migrations.LatestVersion(tenantMigs)

	// Provision two tenants at version 1 only.
	org1, res1 := provisionTestOrg(t, db, starter, "FL1", tenantMigs[:1])
	org2, res2 := provisionTestOrg(t, db, starter, "FL2", tenantMigs[:1])
	if res1.AppliedVersion != 1 || res2.AppliedVersion != 1 {
		t.Fatalf("expected initial version 1, got %d and %d", res1.AppliedVersion, res2.AppliedVersion)
	}

	// Execute MigrateAll with full embedded migrations.
	migrator, err := tenant.NewFleetMigrator(starter, tenant.FleetMigratorConfig{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("NewFleetMigrator: %v", err)
	}
	_, fleetReport, err := migrator.MigrateAll(ctx, false)
	if err != nil {
		t.Fatalf("MigrateAll failed: %v (report=%+v)", err, fleetReport)
	}
	if fleetReport.Failed != 0 {
		t.Fatalf("expected 0 fleet failures, got %d", fleetReport.Failed)
	}

	// Verify both tenants upgraded to latest in platform.organizations and have v2 table.
	for _, org := range []testOrg{org1, org2} {
		var ver int
		if err := db.QueryRowContext(ctx, `SELECT schema_version FROM platform.organizations WHERE id = $1`, org.ID).Scan(&ver); err != nil {
			t.Fatalf("query schema_version for %s: %v", org.ID, err)
		}
		if ver != latest {
			t.Fatalf("expected %s schema_version=%d after MigrateAll, got %d", org.SchemaName, latest, ver)
		}

		var hasTourTable bool
		if err := db.QueryRowContext(ctx, `
SELECT EXISTS (
    SELECT 1 FROM information_schema.tables
    WHERE table_schema = $1 AND table_name = 'product_tour_progress'
)`, org.SchemaName).Scan(&hasTourTable); err != nil {
			t.Fatalf("check product_tour_progress in %s: %v", org.SchemaName, err)
		}
		if !hasTourTable {
			t.Fatalf("expected product_tour_progress table in %s after MigrateAll", org.SchemaName)
		}
	}
}

// -----------------------------------------------------------------------------
// Scenario 16: Individual tenant migration failure isolation
// -----------------------------------------------------------------------------
func TestPG16_IndividualTenantMigrationFailureIsolation(t *testing.T) {
	db, starter, _ := requireTestPostgres(t)
	ctx := context.Background()

	tenantMigs, err := migrations.Tenant()
	if err != nil {
		t.Fatalf("load tenant migrations: %v", err)
	}
	if len(tenantMigs) < 2 {
		t.Fatalf("expected at least 2 tenant migrations to verify failure isolation, got %d", len(tenantMigs))
	}
	latest := migrations.LatestVersion(tenantMigs)

	// Provision two tenants at version 1 only.
	brokenOrg, _ := provisionTestOrg(t, db, starter, "BRK", tenantMigs[:1])
	healthyOrg, _ := provisionTestOrg(t, db, starter, "HLT", tenantMigs[:1])

	// Intentionally sabotage brokenOrg so migration v2 (product_tour_progress index on user_id, app_id) fails cleanly.
	if _, err := db.ExecContext(ctx, fmt.Sprintf(`CREATE TABLE "%s".product_tour_progress (broken_col INT)`, brokenOrg.SchemaName)); err != nil {
		t.Fatalf("sabotage broken tenant schema: %v", err)
	}

	migrator, err := tenant.NewFleetMigrator(starter, tenant.FleetMigratorConfig{Logger: discardLogger()})
	if err != nil {
		t.Fatalf("NewFleetMigrator: %v", err)
	}

	report, err := migrator.MigrateTenants(ctx, false)
	if !errors.Is(err, tenant.ErrFleetMigrationPartialFailure) {
		t.Fatalf("expected ErrFleetMigrationPartialFailure, got %v", err)
	}
	if report.Failed < 1 {
		t.Fatalf("expected at least 1 failed tenant, got %+v", report)
	}

	var brokenRes, healthyRes *tenant.TenantMigrationResult
	for i := range report.Results {
		r := &report.Results[i]
		switch r.OrganizationID {
		case brokenOrg.ID:
			brokenRes = r
		case healthyOrg.ID:
			healthyRes = r
		}
	}
	if brokenRes == nil || healthyRes == nil {
		t.Fatalf("expected both broken and healthy tenants in report, got %+v", report.Results)
	}
	if brokenRes.Status != "FAILED" || brokenRes.Err == nil {
		t.Fatalf("expected broken tenant FAILED with error, got %+v", brokenRes)
	}
	if healthyRes.Status != "MIGRATED" || healthyRes.AppliedVersion != latest {
		t.Fatalf("expected healthy tenant MIGRATED to v%d despite sibling failure, got %+v", latest, healthyRes)
	}

	// Verify platform.organizations.schema_version stayed at 1 for brokenOrg and advanced to latest for healthyOrg.
	var brokenVer, healthyVer int
	if err := db.QueryRowContext(ctx, `SELECT schema_version FROM platform.organizations WHERE id = $1`, brokenOrg.ID).Scan(&brokenVer); err != nil {
		t.Fatalf("query brokenOrg schema_version: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT schema_version FROM platform.organizations WHERE id = $1`, healthyOrg.ID).Scan(&healthyVer); err != nil {
		t.Fatalf("query healthyOrg schema_version: %v", err)
	}
	if brokenVer != 1 {
		t.Fatalf("expected broken tenant schema_version to remain 1, got %d", brokenVer)
	}
	if healthyVer != latest {
		t.Fatalf("expected healthy tenant schema_version to advance to %d, got %d", latest, healthyVer)
	}
}
