---
name: create-postgres-migration
description: >-
  Use this skill when creating or modifying PostgreSQL migrations under
  tevvit-backend/migrations/platform/ or tevvit-backend/migrations/tenant/.
---

# Create a PostgreSQL Migration

## Procedure
1. Review `docs/architecture/DATABASE.md`, `docs/architecture/TENANT_ISOLATION.md`, and `docs/architecture/API_VERSIONING.md`.
2. Choose the exact target directory:
   - Global metadata: `tevvit-backend/migrations/platform/`
   - Per-shop operational tables: `tevvit-backend/migrations/tenant/`
3. Follow **expand-and-contract**: never drop or rename columns still used by deployed `/api/v1` handlers or older mobile builds.
4. Name migration sequentially (`NNNNN_short_description.sql`) with `-- +goose Up` and `-- +goose Down` sections.
5. Enforce UUIDv7 primary keys, `BIGINT` minor units + `CHAR(3)` currency for money, UTC `TIMESTAMPTZ`, foreign keys, check constraints, and appropriate indexes.
6. Test locally against PostgreSQL (`make migrate-up`) and verify idempotency and existing tenant schema compatibility.
