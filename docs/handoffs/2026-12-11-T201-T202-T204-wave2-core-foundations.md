# Handoff: T-201, T-202, T-204 — Wave 2 Core Backend & Contract Foundations

- **Date**: 2026-12-11
- **Task IDs**: `T-201`, `T-202`, `T-204`
- **Agent Roles**: `database-engineer`, `backend-engineer`, `api-contract-engineer`
- **Branches**:
  - `tevvit-backend`: `feature/wave-2-foundation`
  - `tevvit-web`: `feature/wave-2-design-system`

## 1. Summary
Coordinated and completed three parallel P0 Wave 2 foundation tasks across `tevvit-backend` and `tevvit-web`: automated tenant schema provisioning & fleet migrations (`T-201`), Argon2id + HS256 JWT + rotating refresh sessions + CSRF + RBAC authentication (`T-202`), and full backward-compatible OpenAPI v1.1.0 schemas with a typed `@tevvit/api-client` (`T-204`).

## 2. Implemented Functionality
- **Tenant Provisioner & Fleet Migrator (`T-201`, `database-engineer`)**:
  - Added `platform/00003_tenant_provisioning_runs.sql` (`platform.schema_migrations` and `platform.tenant_provisioning_runs`) and embedded deterministic Goose SQL migration loader (`migrations/migrations.go`).
  - Implemented `GenerateSchemaName()` (`crypto/rand` immutable `tenant_<12_hex>`), `WithTenantTx` / `WithSchemaTx` enforcing transaction-local `SET LOCAL search_path TO "<schema>", pg_catalog`, `Provisioner` (schema creation, tenant migrations, default service category seeding, least-privilege role grants, `READY`/`FAILED` ledger), `FleetMigrator` (per-tenant failure isolation + `--dry-run`), and atomic `ReferenceSequenceGenerator` (`INSERT ... ON CONFLICT DO UPDATE ... RETURNING`).
  - Wired `cmd/migrate` CLI subcommands (`up`, `platform-up`, `tenants-up`, `provision`, `status`, `--dry-run`) and added 60-goroutine concurrent multi-tenant pool isolation test in `tests/tenant_isolation_test.go`.
- **Auth, JWT, Rotating Refresh Sessions, CSRF & RBAC (`T-202`, `backend-engineer`)**:
  - Pure Go `internal/modules/auth/domain` with `Audience` (`shop`, `platform_admin`), `RoleKey`, RBAC permission matrix aligned with `ROLES_AND_PERMISSIONS.md`, `User`, `Membership`, `Session`, and `Identity`.
  - `internal/modules/auth/security`: PHC-format Argon2id hasher/verifier (`golang.org/x/crypto/argon2`, OWASP defaults `m=64MiB, t=3, p=2, keyLen=32`), pure-stdlib HS256 JWT issuer/verifier (`alg == HS256` strict check, constant-time HMAC, 15m TTL), and 32-byte `crypto/rand` opaque refresh tokens (SHA-256 hashed at rest).
  - `internal/modules/auth/application`: `Login`, `Refresh` (atomic rotation + full `token_family_id` revocation on reuse detection), `ValidateSession`, `Logout`, `LogoutAll`, and `Me`.
  - `internal/modules/auth/transport` & `internal/platform/httpserver`: `POST /api/v1/auth/login`, `POST /api/v1/auth/refresh`, `POST /api/v1/auth/logout`, `POST /api/v1/auth/logout-all`, `GET /api/v1/me`, `Authenticate`, `RequireAudience`, `RequirePermission`, double-submit `RequireCSRF`, fail-fast JWT config in `internal/config`, and authenticated `producttour` route wiring.
- **OpenAPI v1.1.0 & Typed Web API Client (`T-204`, `api-contract-engineer`)**:
  - Expanded `tevvit-backend/contracts/openapi/openapi.v1.yaml` from `1.0.0` → `1.1.0` (20 → 32 paths, 13 → 89 schemas) covering Auth, Organizations/Branding/Entitlements/Staff/Service Categories, Customers, Work Orders/Transitions/Inspections/Quotations/Payments/Handover/Attachments, and Super Admin Platform endpoints. All money fields use `Money` (`amount_minor: int64`, 3-letter ISO 4217 currency).
  - Updated `tevvit-web/packages/api-client/` (`src/types.ts`, `src/errors.ts`, `src/index.ts`, `tsconfig.json`) with `OpenEnum<T>`, `TevvitApiError`, automatic `X-CSRF-Token` and `Idempotency-Key` support, and updated `tevvit-web/contracts.lock.json` to `1.1.0`.

## 3. Modified / Created Files
- `tevvit-backend/migrations/platform/00003_tenant_provisioning_runs.sql`, `migrations.go`, `migrations_test.go`
- `tevvit-backend/internal/platform/tenant/{tenant,tx,provisioner,fleet_migrator,sequence}.go` + unit tests (`*_test.go`)
- `tevvit-backend/cmd/migrate/{main.go,main_test.go}`
- `tevvit-backend/tests/tenant_isolation_test.go`
- `tevvit-backend/internal/modules/auth/{domain,security,application,transport}/*` + unit/HTTP tests
- `tevvit-backend/internal/config/{config.go,config_test.go}`
- `tevvit-backend/internal/platform/httpserver/{server.go,server_test.go}`
- `tevvit-backend/cmd/api/main.go`
- `tevvit-backend/contracts/openapi/openapi.v1.yaml`
- `tevvit-web/packages/api-client/{tsconfig.json,src/types.ts,src/errors.ts,src/index.ts}`
- `tevvit-web/contracts.lock.json`

## 4. API Contract & Database Migration Changes
- **OpenAPI**: `tevvit-backend/contracts/openapi/openapi.v1.yaml` bumped `1.0.0` → `1.1.0`; automated diff against `HEAD` verified **zero `/api/v1` breaking changes**.
- **Migrations**: Added expand-only `tevvit-backend/migrations/platform/00003_tenant_provisioning_runs.sql`.

## 5. Dependencies & Configuration Changes
- Added `golang.org/x/crypto v0.61.0` to `tevvit-backend/go.mod` (per ADR-0010 for audited Argon2id).
- Added auth config env vars in `tevvit-backend/internal/config/config.go`: `JWT_SECRET` (fail-fast >= 32 chars in `staging`/`production`), `JWT_ACCESS_TTL` (default `15m`), `REFRESH_TOKEN_TTL` (default `720h`), `COOKIE_SECURE`.

## 6. Verification & Actual Test Results
- `cd tevvit-backend && test -z "$(gofmt -l .)" && go vet ./... && go test -race -count=1 ./...`: **PASS** — all 13 test packages passed cleanly with `-race` (`cmd/migrate`, `internal/config`, `internal/modules/auth/{application,domain,security,transport}`, `internal/modules/producttour/{domain,transport}`, `internal/modules/workorders/domain`, `internal/platform/{httpserver,tenant}`, `migrations`, `tests`).
- `cd tevvit-backend && go build ./cmd/api ./cmd/worker ./cmd/migrate`: **PASS** — all 3 binaries compiled cleanly.
- OpenAPI YAML syntax, `$ref` resolution, and backward-compatibility diff against `HEAD`: **PASS** (32 paths, 89 schemas, 0 breaking changes, 0 float types).
- `cd tevvit-web && ./apps/shop-web/node_modules/.bin/tsc -p <target> --noEmit` on `packages/api-client`, `apps/shop-web`, `apps/owner-admin`, `apps/super-admin`: **PASS** (0 errors across all 4 targets).
- Cross-repo isolation check (`grep` excluding `node_modules`/`.next`): **PASS** (zero `../tevvit-backend`, `../tevvit-web`, or `../tevvit-mobile` imports).
- Live PostgreSQL Docker integration tests: **Not Run** (Docker daemon unavailable in sandbox).

## 7. Security Considerations & Known Limitations
- Auth currently wires thread-safe in-memory repositories in `cmd/api/main.go`; PostgreSQL `pgx`/SQL repository adapters for `auth` and `producttour` will be wired alongside database pool initialization in `T-203` / local Docker verification.
- TOTP MFA enforcement for `platform_admin` remains required prior to production Super Admin access (per ADR-0010).
- `pnpm -r typecheck` hit sandbox `spawn EPERM` inside pnpm's child spawner; direct `tsc --noEmit` verified all packages and apps cleanly.

## 8. Outstanding Work & Required Follow-Up
- **`T-203` (`backend-engineer`, now `READY`)**: Implement Organization Onboarding, Branding API, Feature Entitlements, and wire PostgreSQL repositories.
- **`T-205` (`design-system-engineer`, now `READY`)**: Build shared Stitch UI component library in `tevvit-web/packages/ui/`.
- **`T-206` (`flutter-engineer`, `READY`)**: Implement Flutter Auth (`tevvit_mobile_login`), `flutter_secure_storage`, GoRouter, dynamic theme extension, and app version check against OpenAPI v1.1.0.
- **`T-208` (`qa-engineer`, `READY`)**: Independent QA verification of brand motion fidelity, reduced motion, and splash startup.
