# T-402 Founder Acceptance Environment Preparation

- **Date / Time**: 2026-12-14 00:03 IST
- **Scope**: Prepare the regular local development environment for hands-on Phase C acceptance.
- **Disposition**: Preparation complete up to the authorization gate. **No regular tenant migrations were committed/applied. Founder authorization is required before `00004`/`00005` are applied to `tevvit_dev`.** Phase C acceptance remains pending; Phase D has not started.

## Stack and application status

- The T-402 PostgreSQL container was inspected and confirmed as `tevvit-t402-e2e-postgres` with label `tevvit.t402.e2e=true`, database `tevvit_t402`, and host port `127.0.0.1:55432`. Its API listener on `:8080` was confirmed to be the `.dev/t402-e2e/api` binary. Only that process and the labeled disposable container were stopped. The `--rm` container is now absent; ports `55432` and `8080` are free. A stale T-402 PID file was removed. The regular `tevvit-postgres` container and its volume were not targeted.
- The regular `tevvit-postgres` container was initially stopped. It was started by exact container name, preserving its named volume `tevvit-backend_tevvit_pgdata`. It is PostgreSQL `17.12`, serving `tevvit_dev` on the host mapping `127.0.0.1:5432`; database size was approximately `20 MB`.
- Shop, Owner Admin, and HQ frontend listeners remain on ports `3000`, `3001`, and `3002`; all returned HTTP `200`. No API listener is active on `:8080`, so authenticated hands-on workflows cannot run until the regular API is started after the migration authorization gate.

## Preserved successful verification evidence

The successful Playwright report tree remains at `tevvit-web/apps/shop-web/e2e/results/` and `e2e/report/`. The JUnit XML states 15 tests, zero failures, zero skipped; `.last-run.json` reports passed/no failures. Archive: `tevvit-web/apps/shop-web/e2e/artifacts/t402-playwright-2026-12-13-final-pass.tar.gz` (SHA-256 `7c309fa4d5cca1c3aef6dfc4a3a78f8d860bea3dbb5e150aef3fb95f901558db`). Prior final engineering evidence remains 45/45 isolated PostgreSQL integration tests, full Go race suite, web/E2E typechecks, 61/61 shared UI tests, three production builds, Flutter analyze clean and 54/54 Flutter tests. This environment preparation did not rerun that suite.

## Regular database identity and migration inventory

The regular target was verified through the host mapping and inspected Docker container address before running migrator status. `cmd/migrate status` reports platform version **5/5** and tenant target version **5**. All three active, ready tenant schemas are at version **3**, so migrations **00004** and **00005** are pending for each:

| Organization slug | Organization ID | Tenant schema | Current → target |
|---|---|---|---:|
| `nidtech` | `fe9df841-1c93-496d-a010-f1dbb8f5f4ed` | `tenant_8e5c45edee9d` | 3 → 5 |
| `pc03-org1-01a26a92` | `2c1b4272-c250-4680-bc90-378315cf6311` | `tenant_6276eb390fa3` | 3 → 5 |
| `pc03-org2-01a26a92` | `3afceb52-cd7d-48cc-a0f8-bc463fec43e8` | `tenant_8e105bf56355` | 3 → 5 |

`00004_preserve_handover_type.sql` replaces the handover check constraint with one that admits the specific repaired/rejected handover types while retaining legacy values. `00005_persist_inspection_reason.sql` adds a nullable `TEXT` column. At inspection time, all three tenants had zero handover rows and no `inspections.reason` column. No customer or work-order details were read.

The command `go run ./cmd/migrate up --dry-run` was run and reports the embedded target versions (`platform 5`, `tenant 5`); code inspection confirms this CLI form is an **offline migration inventory**, not a database-aware per-tenant plan. To validate the actual SQL without applying it, both Up bodies were executed against all three target schemas in one PostgreSQL transaction with a 3-second lock timeout and 20-second statement timeout. Assertions confirmed the expanded handover check and new nullable reason column in each schema inside the transaction. The transaction was rolled back; follow-up checks confirm all tenant ledger versions remain at 3 and no reason column persisted.

## Verified backup

- **Path**: `/Users/nadeerep/my_projects/tevvit/tevvit-backend/.dev/backups/tevvit_dev-pre-t402-migrations-20261213.dump`
- **Format / size / permissions**: PostgreSQL custom archive, 163,410 bytes, mode `0600`; containing directory mode `0700`. `.dev/` is ignored by Git.
- **SHA-256**: `a771ccb8e9f446c6338206540bb76ba323efc27d7a4676eed9022f5a15d030a2`
- **Verification**: `pg_restore --list` succeeded. The dump was also fully restored into the previously unused temporary database `tevvit_dev_t402_backup_verify_20261214`; its three organizations, tenant versions (all 3), and platform migration version (5) matched. That exact temporary database and the temporary in-container dump copy were removed. `tevvit_dev` was not changed by the restore check.

## Risks and rollback

- Fleet `up` targets all registered tenants. Applying now affects the three rows/schemas above, including NidTech. `00004` alters the handover constraint and can take a table lock while PostgreSQL validates existing rows; there are currently no handover rows. `00005` is an additive nullable column and has no data backfill. Both DDLs passed the transactional dry-run for each schema.
- If founder acceptance writes `DELIVERED_REPAIRED` or `RETURNED_REJECTED` handovers or non-null inspection reasons after migration, the migration Down SQL is not a safe general rollback: the v4 Down constraint excludes the new handover values, while the v5 Down drops and loses stored reasons. The CLI exposes no `down` subcommand.
- **Exact pre-migration rollback**: stop the regular API/worker and any clients writing `tevvit_dev`; take and retain a separate post-migration snapshot for forensic recovery; re-verify the target database; then restore the verified pre-migration archive with `pg_restore --clean --if-exists --exit-on-error --no-owner --no-privileges --dbname="$TEVVIT_DEV_DATABASE_URL" /Users/nadeerep/my_projects/tevvit/tevvit-backend/.dev/backups/tevvit_dev-pre-t402-migrations-20261213.dump`. This restores the entire database to the backup point and discards every change made after that backup, not just the migrations. Do not run this without founder authorization and a review of post-backup writes. If preserving acceptance data is necessary, stop and use a forward-fix plan instead of restoring or running Down SQL.
- If a fleet migration fails partway, stop the API and inspect each tenant with `cmd/migrate status`; tenant migrations run per schema, so already completed tenants may be at v5 while others remain at v3. Do not run cleanup or manually drop/change tenant objects. Preserve both pre- and post-attempt backups, diagnose, then use `up` only after approval.

## Founder authorization gate

**Not executed:** no migration was applied to `tevvit_dev`. Authorization is requested for the exact operation `DATABASE_URL=<verified local tevvit_dev DSN> go run ./cmd/migrate up`, which applies pending platform and fleet tenant migrations. Platform is already current; the expected tenant effect is v3 → v5 on the three listed schemas. After authorization, verify `cmd/migrate status` shows all three at v5 before starting the regular API and beginning browser-based founder acceptance. No Phase D or T-214 WhatsApp activity is included.

**T-402 engineering verification remains acknowledged; founder acceptance remains open.**

## Founder authorization executed — migration and runtime results (2026-12-14 00:15 IST)

Founder authorization was received before the following operation. Immediately beforehand, the `tevvit_dev` target was rechecked through `127.0.0.1:5432` mapped to the inspected `tevvit-postgres` container, and the backup SHA-256 and `pg_restore --list` integrity were reverified. The pre-migration fleet status still matched the approved scope exactly: platform v5, three ready tenant schemas at v3, target v5.

The official `go run ./cmd/migrate up` completed against the explicitly verified `tevvit_dev` DSN:

- Platform migration versions 1–5 were already current and skipped.
- Tenant migrations 00004 and 00005 ran for all three approved schemas. Fleet result: 3 succeeded, 0 failed, 0 skipped; each moved from v3 to v5.
- A fresh `go run ./cmd/migrate status` confirms platform v5/5 and all three tenant schemas at v5.
- Catalog verification confirms each handover constraint admits `DELIVERED_REPAIRED` and `RETURNED_REJECTED`, and each `inspections.reason` column exists as nullable `TEXT`.

To confirm existing data, the verified pre-migration backup was restored again to a temporary comparison database. The post-migration database matched the backup in row count and content fingerprint for **47 platform/tenant data tables and 150 rows**, normalizing only expected migration metadata (`schema_migrations`, organization `schema_version`/`updated_at`, and the new nullable `inspections.reason` column). The organization IDs, slugs, schemas, active/ready states, and row count remain the same; NidTech was included and no customer/work-order data was changed. The exact temporary comparison database and in-container dump copy were removed. No reset, reseed, broad cleanup, or existing-record deletion was run.

### Regular API and frontend readiness

- Started the regular API from current source on `0.0.0.0:8080` with PostgreSQL persistence. Startup logs report `persistence="postgres"`; startup ping succeeded. `/healthz` and database-backed `/readyz` both return **200**.
- The regular `.env` has `WHATSAPP_PROVIDER=mock`; the API was launched with `WHATSAPP_PROVIDER=mock`, `EMAIL_PROVIDER=mock`, and `STORAGE_PROVIDER=mock` explicitly. No background worker is running, so no WhatsApp automation or external send is active. No T-214 files or work were changed.
- The three existing Next.js servers initially served stale chunks (404s), leaving Shop on “Restoring.” I stopped only the three process trees verified as the Shop, Owner Admin, and HQ `next dev` servers, restarted them with `NEXT_PUBLIC_API_BASE_URL=http://localhost:8080/api/v1`, and confirmed each generated fresh chunks. Targeted non-mutating browser checks now pass for all three: HTTP 200, hydrated login screen, password visibility toggle, recovery dialog, and no page errors. Each frontend-origin browser fetch to `/api/v1/auth/recovery-config` returned 200; Shop CORS preflight returned 204 with the correct allowed origin.
- Authentication checks: a single login request for a nonexistent address returned the expected `401 INVALID_CREDENTIALS`; an unauthenticated protected HQ API request returned `401`. No valid founder credential was available to verify a successful login, and no password was reset or guessed. The UI is prepared for the founder to sign in with an existing credential.
- The full engineering suite was not rerun. The prior 15/15 Playwright report and artifact archive remain unchanged.

**Disposition:** regular local environment is prepared for hands-on founder acceptance. API and three frontend dev servers are running; WhatsApp automation remains disabled. Successful authenticated sign-in and end-to-end founder workflows are for the founder to exercise. Founder acceptance remains open; do not begin Phase D.
