# Backup, Disaster Recovery & Tenant Restore Procedures

> **Principle**: An untested backup is not a verified recovery solution. Restore drills must run before production launch and monthly thereafter.

## 1. Targets (Phase 1 Baseline)
- **RPO (Recovery Point Objective)**: `<= 15 minutes` (RDS automated PITR or continuous WAL archiving to encrypted S3) / `<= 24 hours` for nightly logical snapshots.
- **RTO (Recovery Time Objective)**: `<= 2 hours` for full cluster restoration.

## 2. Backup Strategy
- **Full Cluster Backup**: Daily encrypted `pg_dump --format=custom` (plus RDS PITR or WAL-G if self-hosted) uploaded to a separate, versioned, SSE-KMS encrypted S3 backup bucket with lifecycle retention (30 daily, 12 monthly).
- **Object Storage (S3)**: Bucket versioning enabled on private tenant upload bucket.

## 3. Schema-per-Tenant Consistency During Restore
Because `tenant_<id>` schemas reference `platform.organizations` and `platform.users` (UUIDs):
- **Full Disaster Recovery**: Restoring the full database snapshot restores `platform` + all `tenant_*` schemas atomically at the exact same transaction point.
- **Single-Tenant Logical Restore**:
  1. Restore backup into an isolated temporary PostgreSQL instance.
  2. Export the specific tenant schema (`pg_dump -n tenant_xxxx`) AND verify matching `platform.organizations` (`schema_version`), `organization_memberships`, and `subscription_agreements` rows.
  3. Reconcile any schema version delta via `cmd/migrate` before re-enabling tenant traffic.
- **Tenant Export**: `pg_dump -n tenant_xxxx` + tenant S3 prefix `organizations/{org_uuid}/` provides clean customer data portability.
