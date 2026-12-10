# ADR-0007: Schema-per-Tenant Multi-Tenancy Strategy

- **Decision ID**: ADR-0007
- **Date**: 2026-12-10
- **Status**: **Proposed** *(Default reference architecture per founder preference; requires formal ratification before irreversible production database deployment)*

## Context
Tevvit is a multi-tenant SaaS platform where strict tenant data isolation is mandatory. The founder has expressed a preference for separate PostgreSQL schemas per shop. Before locking production infrastructure, we formally evaluate the three standard PostgreSQL multi-tenancy patterns.

## Options Considered

| Criterion | Option A: Shared Schema + `organization_id` + RLS | Option B: Schema-per-Tenant (One PostgreSQL DB) | Option C: Database-per-Tenant |
| :--- | :--- | :--- | :--- |
| **Logical Isolation** | Relies on `WHERE organization_id` + PostgreSQL Row-Level Security (RLS) policies | Separate table namespaces (`tenant_<id>`) + transaction-local `SET LOCAL search_path` + role grants | Strongest physical DB boundary |
| **Migration Complexity** | Low (single schema migration) | Medium (must run tenant migrations across N schemas with version tracking & failure isolation) | High (separate connections & migration orchestration per DB) |
| **Connection Pooling** | Standard `pgxpool` | Standard `pgxpool` with `SET LOCAL search_path` + disabled cross-schema prepared statement caching | Severe overhead (separate pool per tenant or PgBouncer complexity) |
| **Backup & Tenant Export** | Easy full DB backup; tenant-only export requires filtered queries | Easy full DB backup (`pg_dump`) + clean single-schema dump (`pg_dump -n tenant_xxx`) | Easy single-DB dump; fleet backup orchestration complex |
| **Operational Cost (Phase 1)** | Lowest | Low (one PostgreSQL instance) | High |
| **Scalability Ceiling** | 10,000+ tenants | Smooth up to ~500–1,000 tenants per DB cluster (PostgreSQL catalog bloat beyond several thousand schemas) | Limited by DB count & connections |

## Selected Decision
Proceed with **Option B: Schema-per-Tenant within one PostgreSQL 17 database** (`platform` global schema + `tenant_<immutable_hex>` per organization) as the local and Phase 1 reference implementation.

## Justification
- Aligns with founder preference for strong physical table separation between shops.
- Enables clean per-tenant data export (`pg_dump -n tenant_xxx`) and straightforward tenant offboarding/archival.
- Keeps Phase 1 infrastructure lean (single PostgreSQL instance) unlike DB-per-tenant.
- Tevvit's commercial B2B SaaS growth profile (dozens to hundreds of subscribed service businesses in Years 1–2) sits well within PostgreSQL's comfortable schema-per-tenant operating envelope.

## Consequences
- All tenant queries **must** run through `tenant.WithTenantTx` using `SET LOCAL search_path TO <quoted_schema>, pg_catalog`.
- Cross-schema prepared statement caching must be disabled on tenant pools (`pgx.QueryExecModeSimpleProtocol` or `QueryExecModeExec`).
- `cmd/migrate` must track `schema_version` per tenant in `platform.organizations` and support safe retryable fleet migrations.

## Risks
- **Pool leakage**: Mitigated by strictly banning session-level `SET search_path` and testing concurrent multi-tenant pool isolation in CI.
- **Catalog scaling past ~1,000 tenants**: Mitigated by clean tenant registry abstraction (`platform.organizations` can route future shards/clusters if needed).
- **Cross-tenant restore consistency**: Restoring one tenant schema must reconcile `platform.organizations` and `organization_memberships` references (documented in `BACKUP_AND_RESTORE.md`).

## Follow-Up Requirements
- Founder ratification of ADR-0007 before production launch.
- Mandatory automated concurrency & cross-tenant isolation test suite in `backend/tests/`.
