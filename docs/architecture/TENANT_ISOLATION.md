# Tenant Isolation & Schema Provisioning Architecture

## 1. Defense-in-Depth Isolation Guarantees

Schema namespaces alone do not guarantee security. Tevvit enforces five layered controls:

1. **Immutable Server-Generated Schema Names**: Every organization receives an immutable internal schema name `tenant_<8_hex_chars>` (e.g., `tenant_a81f02c9`) stored in `platform.organizations`. User input, slugs, and HTTP headers are **never** interpolated into schema identifiers.
2. **Strict Identifier Validation**: `internal/platform/tenant` validates schema names against `^tenant_[a-f0-9]{8,16}$` and quotes them via `pgx.Identifier{schema}.Sanitize()`.
3. **Transaction-Scoped `SET LOCAL search_path`**:
   - Tenant repositories **never** receive raw `*pgxpool.Pool`.
   - They must acquire a tenant-scoped transaction via `tenant.WithTenantTx(ctx, pool, tenantCtx, fn)`.
   - Inside the transaction, the helper executes `SET LOCAL search_path TO <quoted_tenant_schema>, pg_catalog`.
   - Because `SET LOCAL` is strictly transaction-scoped, releasing the connection back to `pgxpool` **automatically resets** `search_path`, eliminating cross-tenant pool contamination.
4. **Prepared Statement Compatibility**: Because PostgreSQL caches prepared statements against resolved OIDs per connection, tenant-scoped `pgx` pools use `pgx.QueryExecModeSimpleProtocol` or `QueryExecModeExec` (disabling cross-schema statement caching) for tenant queries so a cached plan from `tenant_a` can never execute against `tenant_b`.
5. **Least-Privilege PostgreSQL Roles**:
   - `tevvit_app` has `USAGE` (not `CREATE`) on tenant schemas and `SELECT/INSERT/UPDATE/DELETE` on approved tables only; `REVOKE CREATE ON SCHEMA public FROM PUBLIC` is enforced at DB init.

## 2. Tenant Provisioning Flow

```mermaid
sequenceDiagram
    participant SA as Super Admin
    participant API as Go Backend
    participant PG as PostgreSQL
    participant MIG as Tenant Migrator

    SA->>API: POST /api/v1/platform/organizations
    API->>PG: INSERT platform.organizations (status=PROVISIONING, schema=tenant_xxxx)
    API->>PG: INSERT platform.tenant_provisioning_runs (status=RUNNING)
    API->>PG: CREATE SCHEMA tenant_xxxx
    API->>MIG: Apply versioned migrations/tenant/*.sql inside tenant_xxxx
    MIG-->>API: Applied version N
    API->>PG: Seed default service categories & role metadata
    API->>PG: GRANT USAGE & DML to tevvit_app / tevvit_worker
    API->>PG: UPDATE organizations SET provisioning_status='READY', schema_version=N
    API-->>SA: 201 Created (Organization ready for activation)
```

## 3. Safe Failure Recovery & Multi-Tenant Migrations

- If any provisioning step fails, `tenant_provisioning_runs` records the failed step and error; the organization remains `PROVISIONING_FAILED` and **cannot be activated** (`BR-02`).
- Re-running provisioning is idempotent (migrations track applied versions per tenant schema).
- Fleet-wide tenant migrations run sequentially or in bounded batches via `cmd/migrate tenant-up`, tracking `schema_version` per tenant so a failure in one tenant halts cleanly without corrupting others.
