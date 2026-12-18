# PostgreSQL Integration Verification Runbook

This runbook describes how a local maintainer or CI runner executes Tevvit's **real PostgreSQL 17 integration verification suite** (`tevvit-backend/tests/postgres_integration_test.go`) and live migrator (`cmd/migrate`) against a running PostgreSQL instance.

> **Verification Status (`T-213` Foundation + Operational + HTTP Process-Restart Acceptance — 36/36 PASS)**: On **2026-12-11**, the maintainer executed `make test-integration` (`go test -tags=integration -race -count=1 -v ./tests/...`) locally on macOS (`Docker Engine 29.10.1`, `Docker Compose v5.8.1`, `postgres:17-alpine`, container `tevvit-postgres`, `127.0.0.1:5432`, database `tevvit_dev`). All **36/36** top-level tests passed with `-race` and test cache disabled (`16/16` foundation `TestPG01`–`TestPG16` + `17/17` operational `TestPGOps01`–`TestPGOps17` + `2/2` tenant context + `1/1` `TestPGHTTP01_FullRepairShopWorkflowAndProcessRestart` in `0.77s`; `PASS ok github.com/tevvit/tevvit-backend/tests 6.405s`; 0 race failures).
>
> **Scope Note**: These tests were executed by the maintainer on an actual local PostgreSQL 17 instance (not inside the agent sandbox). The PostgreSQL-backed HTTP runtime persistence gate is **PASSED**; external integrations (WhatsApp live delivery, Cloudinary live upload), founder brand asset sign-off, and live browser QA remain separate acceptance gates.
>
> **Security Rule**: Never include production database credentials in documentation or scripts. All commands below target local Docker Compose (`127.0.0.1:5432/tevvit_dev`) and derive credentials from `tevvit-backend/docker-compose.yml` / local `.env`.

---

## 0. One-Command Local Regression Runner (Recommended)

After starting local PostgreSQL (`docker compose up -d postgres`), run:

```bash
cd tevvit-backend
make test-integration
```

This invokes `./scripts/test-postgres-integration.sh`, which:
- Verifies Docker is installed and running.
- Verifies the `tevvit-postgres` container is `healthy`.
- Derives `POSTGRES_DB` (`tevvit_dev`), `POSTGRES_ADMIN_USER`, and `POSTGRES_ADMIN_PASSWORD` from `.env` / `docker-compose.yml` defaults without printing credentials.
- Connects via `127.0.0.1` (avoiding IPv6 `localhost` issues on macOS).
- Refuses to execute against non-local or `APP_ENV=production` databases.
- Runs `go test -tags=integration -race -count=1 -v ./tests/...` and exits non-zero on any failure.

---

## 1. Prerequisites

- Docker Desktop / Docker Engine with `docker compose`
- Go `1.26+`
- Optional: `psql` CLI (or run `psql` inside the `tevvit-postgres` container)

---

## 2. Start Local PostgreSQL 17

From the `tevvit-backend/` directory:

```bash
cd tevvit-backend
docker compose up -d postgres
```

Verify PostgreSQL is healthy and accepting connections:

```bash
docker compose ps postgres
docker compose exec postgres pg_isready -U tevvit_admin -d tevvit_dev
```

Expected output:

```text
/var/run/postgresql:5432 - accepting connections
```

---

## 3. Verify PostgreSQL Roles & Baseline Security (`psql`)

Confirm that `tevvit_admin`, `tevvit_app`, and `tevvit_worker` exist and `PUBLIC` cannot create objects in `public`:

```bash
docker compose exec postgres psql -U tevvit_admin -d tevvit_dev -c "\du"
```

```bash
docker compose exec postgres psql -U tevvit_admin -d tevvit_dev -c "
SELECT nspname,
       has_schema_privilege('public', nspname, 'CREATE') AS public_can_create
FROM pg_namespace
WHERE nspname IN ('public', 'platform');
"
```

If you started PostgreSQL without the init script (for example, an existing local Postgres instance), create the least-privilege roles once:

```bash
docker compose exec postgres psql -U tevvit_admin -d tevvit_dev -c "
REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA IF NOT EXISTS platform;
DO \$\$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = 'tevvit_app') THEN
        CREATE ROLE tevvit_app LOGIN PASSWORD 'change_me_local_dev_only';
    END IF;
    IF NOT EXISTS (SELECT FROM pg_catalog.pg_roles WHERE rolname = 'tevvit_worker') THEN
        CREATE ROLE tevvit_worker LOGIN PASSWORD 'change_me_local_worker_only';
    END IF;
END
\$\$;
"
```

---

## 4. Verify `cmd/migrate` Against Live PostgreSQL

`cmd/migrate` connects using `pgx/v5/stdlib` via `tenant.OpenPostgresPool`, which unconditionally enforces `pgx.QueryExecModeSimpleProtocol` (disabling cross-schema prepared statement caching per ADR-0007).

### 4.1 Offline Dry-Run (No DB connection required)

```bash
cd tevvit-backend
go run ./cmd/migrate up --dry-run
```

### 4.2 Live Platform & Fleet Migrations

Derive credentials from your local `tevvit-backend/.env` or `docker-compose.yml` (`POSTGRES_ADMIN_USER`, `POSTGRES_ADMIN_PASSWORD`, `POSTGRES_DB=tevvit_dev`) and always use `127.0.0.1` (never `localhost`) to avoid IPv6 resolution mismatches:

```bash
cd tevvit-backend
export DATABASE_URL="postgres://${POSTGRES_ADMIN_USER:-tevvit_admin}:${POSTGRES_ADMIN_PASSWORD:-change_me_local_admin_only}@127.0.0.1:${POSTGRES_PORT:-5432}/${POSTGRES_DB:-tevvit_dev}?sslmode=disable"
go run ./cmd/migrate platform-up
go run ./cmd/migrate up
go run ./cmd/migrate status
```

### 4.3 Safe procedure for regular `tevvit_dev` (documented, not executed for T-402)

T-402 migrations `00004_preserve_handover_type.sql` and `00005_persist_inspection_reason.sql` have only been applied to the disposable `tevvit_t402` database. Apply them to the regular development fleet only in a separately scheduled maintenance step after reviewing the target and backup. The fleet `up` command applies pending platform and tenant migrations to registered tenants; do not hand-edit tenant schemas or run broad QA cleanup.

1. Set `TEVVIT_DEV_DATABASE_URL` from the local development `.env` without printing or committing it. Confirm the target explicitly before any migration command:

   ```bash
   psql "$TEVVIT_DEV_DATABASE_URL" -X -Atc "SELECT current_database(), inet_server_addr(), inet_server_port();"
   ```

   Proceed only if it reports the intended local `tevvit_dev` database and local server. Stop if the database name, host, or port differs.

2. Create and verify a custom-format backup outside the repository. Use the local URL and retain the backup until post-migration verification is complete:

   ```bash
   pg_dump --format=custom --file="$TMPDIR/tevvit_dev-before-t402-migrations.dump" "$TEVVIT_DEV_DATABASE_URL"
   pg_restore --list "$TMPDIR/tevvit_dev-before-t402-migrations.dump" >/dev/null
   ```

3. Inspect what is pending without applying DDL, and record the current migration status:

   ```bash
   cd tevvit-backend
   DATABASE_URL="$TEVVIT_DEV_DATABASE_URL" go run ./cmd/migrate status
   DATABASE_URL="$TEVVIT_DEV_DATABASE_URL" go run ./cmd/migrate up --dry-run
   ```

   Confirm the dry-run targets only the intended local platform and registered tenant schemas and includes the expected tenant versions. If unexpected organizations/schemas are listed, stop for review.

4. After the target, backup, and dry-run have been reviewed, apply through the fleet migrator and verify its recorded state:

   ```bash
   DATABASE_URL="$TEVVIT_DEV_DATABASE_URL" go run ./cmd/migrate up
   DATABASE_URL="$TEVVIT_DEV_DATABASE_URL" go run ./cmd/migrate status
   ```

   Confirm tenant migration versions and inspect that each migrated tenant has the expanded handover constraint and nullable `work_order_inspections.reason` column. Do not use `make test-integration` as a migration command; it runs integration tests with destructive per-test cleanup. This procedure is guidance only: **it was not executed against `tevvit_dev` for T-402**.

---

## 5. Run the 16-Scenario Real PostgreSQL Integration Suite

Prefer `make test-integration` (which guards against non-local hosts and never prints credentials). To invoke `go test` directly against local Docker Compose (`127.0.0.1:5432/tevvit_dev`):

```bash
cd tevvit-backend
TEVVIT_TEST_DATABASE_URL="postgres://${POSTGRES_ADMIN_USER:-tevvit_admin}:${POSTGRES_ADMIN_PASSWORD:-change_me_local_admin_only}@127.0.0.1:${POSTGRES_PORT:-5432}/${POSTGRES_DB:-tevvit_dev}?sslmode=disable" \
  go test -tags=integration -race -count=1 -v ./tests/...
```

Every test creates isolated `tenant_<hex>` schemas with unique UUIDs and registers `t.Cleanup` hooks to drop its test schemas and remove its test `platform.organizations` / `platform.tenant_provisioning_runs` rows upon completion.

### Scenarios Verified (`tests/postgres_integration_test.go`)

| # | Test Function | Verification Scope |
| :--- | :--- | :--- |
| 1 | `TestPG01_PlatformMigrationsIdempotency` | `MigratePlatform` idempotency, re-run safety, `platform.schema_migrations` ledger & core tables |
| 2 | `TestPG02_TenantMigrations` | All `migrations/tenant/*.sql` tables created inside tenant schema & recorded in `schema_migrations` |
| 3 | `TestPG03_OrganizationSchemaCreation` | `CREATE SCHEMA`, immutable `tenant_<hex>` generation/validation, rejection of invalid identifiers |
| 4 | `TestPG04_DefaultDataSeeding` | Default `service_categories` seeded and idempotent on re-run (`ON CONFLICT DO NOTHING`) |
| 5 | `TestPG05_TenantProvisioningRetries` | Re-running `Provision` on an existing tenant succeeds with 0 duplicate migrations |
| 6 | `TestPG06_FailedProvisioningRecovery` | Mid-run failure marks org & run `FAILED` with error details, followed by clean recovery to `READY` |
| 7 | `TestPG07_ConcurrentOrganizationProvisioning` | 6 concurrent `Provision` runs complete without deadlocks or schema collisions |
| 8 | `TestPG08_ConcurrentReferenceSequenceGeneration` | 50 concurrent goroutines on real `reference_sequences` produce 50 unique contiguous IDs (`000001`–`000050`) |
| 9 | `TestPG09_TransactionRollback` | Rolled-back `WithTenantTx` writes leave 0 rows and do not pollute `search_path` |
| 10 | `TestPG10_TenantSchemaIsolation` | Data inserted in Tenant A is completely invisible from Tenant B |
| 11 | `TestPG11_TransactionLocalSearchPathReset` | `SET LOCAL search_path` resets after both `COMMIT` and `ROLLBACK` on the exact same `pg_backend_pid()` |
| 12 | `TestPG12_ConnectionPoolReuseStress` | Constrained pool (`MaxOpenConns = 2`) with 36 concurrent goroutines across 3 tenants, zero cross-tenant leakage |
| 13 | `TestPG13_CrossTenantAccessAttempts` | Querying Tenant A's UUID from Tenant B returns `sql.ErrNoRows`; invalid schema names & missing context rejected |
| 14 | `TestPG14_DatabaseRolePermissions` | `tevvit_app` & `tevvit_worker` have `USAGE` + DML (`SELECT/INSERT/UPDATE/DELETE`) via `SET LOCAL ROLE`, and are denied `CREATE TABLE` & `DROP SCHEMA` |
| 15 | `TestPG15_FleetMigration` | `MigrateAll` upgrades multiple tenants from v1 to latest and updates `platform.organizations.schema_version` |
| 16 | `TestPG16_IndividualTenantMigrationFailureIsolation` | Intentionally broken tenant fails without advancing its `schema_version` while sibling tenant migrates cleanly |

---

## 6. Teardown

To stop PostgreSQL while preserving local data:

```bash
cd tevvit-backend
docker compose stop postgres
```

To reset the local PostgreSQL volume completely:

```bash
cd tevvit-backend
docker compose down -v
```
