---
name: provision-tenant
description: >-
  Use this skill when implementing, testing, or troubleshooting automated
  tenant schema provisioning in Tevvit.
---

# Provision a Tevvit Tenant

## Procedure
1. Read `docs/architecture/TENANT_ISOLATION.md` and `docs/decisions/ADR-0007-schema-per-tenant-strategy.md`.
2. Generate an immutable internal schema name (`tenant_<8_hex_chars>`) — never derive it from organization name or slug.
3. Insert `platform.organizations` (`provisioning_status = 'PROVISIONING'`) and `platform.tenant_provisioning_runs` (`status = 'RUNNING'`).
4. Execute `CREATE SCHEMA` using strictly validated/quoted identifier, run all `tevvit-backend/migrations/tenant/*.sql` inside that schema, seed default service categories, and grant least-privilege `USAGE`/DML to `tevvit_app` and `tevvit_worker`.
5. Update `provisioning_status = 'READY'` and `schema_version = <latest>` only after every step succeeds.
6. Verify cross-tenant isolation via `tevvit-backend/tests/tenant_isolation_test.go`.
