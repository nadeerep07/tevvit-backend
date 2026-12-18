# Session 2 S1 — Server-Side Session Lifecycle

**Date:** 2026-12-14 (IST)
**Scope:** Founder-approved Stage S1 only
**Status:** Implemented; auth contract/client coordination remains open

## Implementation

- Added server-configurable access, idle, and absolute limits for HQ (`5m/10m/4h`), Owner Admin (`10m/15m/8h`), Workspace (`15m/30m/12h`), and Flutter (`15m/30m/12h`). HQ selection is forced by `platform_admin` audience; shop session classification uses the app scope or the explicit mobile client type.
- Access tokens use the selected policy TTL. The server stores session policy, absolute deadline, and last activity. Refresh rotation carries the original absolute deadline and activity forward; PostgreSQL and in-memory rotation reject a changed family deadline/policy and enforce the deadline and idle window before rotating.
- Authenticated requests enforce idle and absolute expiry. Activity advances only when the request carries `X-Tevvit-User-Activity: 1`; the server timestamps it. No timestamp supplied by a client is read. Refresh and unmarked polling do not advance idle time.
- Refresh token hashes remain SHA-256 at rest. Existing atomic `SELECT ... FOR UPDATE` rotation and token-family replay revocation are preserved. Cookies now expire with the server-issued refresh-token lifetime, which is capped at the session absolute deadline.
- Added machine errors `SESSION_IDLE_EXPIRED` and `SESSION_ABSOLUTE_EXPIRED`, plus `session_expires_at`, `idle_expires_at`, and `session_policy` in login/refresh JSON. Refresh expiry metadata is server generated.
- Added `SESSION_{HQ,OWNER_ADMIN,WORKSPACE,MOBILE}_{ACCESS_TOKEN_TTL,IDLE_TIMEOUT,ABSOLUTE_TIMEOUT}` overrides. Invalid values fail configuration loading.
- Added Flutter `client_type: mobile` on login so the backend can select the approved mobile policy without changing token storage or refresh payload compatibility.

## Migration and security decisions

Migration `00006_bounded_auth_sessions.sql` is additive and expand-only. The platform migration directory had `00001`–`00005`; `00006` was free when checked and was reserved by the founder for this S1 work. No migration ran against `tevvit_dev`.

Legacy sessions have no reliable app or activity metadata. The backfill sets HQ rows to the 4-hour policy and all legacy shop rows to the stricter 8-hour Owner Admin policy. It clamps each absolute deadline to the earlier of the existing refresh expiry and the original creation time plus that policy lifetime. `last_activity_at` begins at migration time because older activity cannot be reconstructed. A row already beyond its clamped absolute deadline is rejected; migration does not grant it a new absolute lifetime.

The activity header is an intent signal, not proof of human presence. It carries no time value; authenticated server code uses its own clock. The client must set it only for direct user interactions. S2 must wire that rule into web actions and ensure timers, polling, automatic refresh, and service workers never send it.

## Verification

- `go test -race ./internal/modules/auth/... ./internal/config ./internal/platform/postgres ./internal/platform/httpserver ./cmd/api ./tests/...` — **PASS**.
- `go test -tags=integration -run '^$' ./tests/...` — **PASS** (integration suite compiles).
- `TestPGSessionSecurity_BoundedLifecycleRotationActivityAndReplay` with `-race`, against a fresh temporary PostgreSQL database — **PASS**. Covers policy TTL, hashed refresh persistence, unmarked polling, server-timed activity, refresh rotation preserving absolute/activity, idle expiry, absolute expiry, and replay revocation. The temporary database was dropped. No data was read from or written to `tevvit_dev`.
- Full isolated PostgreSQL integration suite with `-race` — **PARTIAL / BLOCKED**. After Session 1's untracked platform migration `00007_phase_d_saas_billing.sql` appeared, the suite was rerun against a fresh isolated database. Eight organization-onboarding scenarios still return a generic 500 in the T-506 onboarding path. This task did not alter billing files; Session 1 needs to diagnose those failures before the broad suite can pass. The isolated session lifecycle regression passes independently.

## Shared-file coordination still required

- `contracts/openapi/openapi.v1.yaml` already contains unrelated uncommitted edits. Backend auth responses include additive expiry fields, but the auth response schemas and expiry error codes are not yet synchronized there. Per the ownership agreement, no shared contract edit was made pending Session 1 coordination.
- `tevvit-web/contracts.lock.json`, generated/shared API-client types, and Flutter API types were not changed. Coordinate contract review and client generation with Session 1 before those shared edits. S2 needs the authoritative expiry metadata and activity header represented in the contract/client API.
- Cross-tenant PostgreSQL scenarios were not completed in this run because the full integration suite is blocked by the T-506 migration dependency. Existing tenant isolation code was not modified.

## Files changed

- `internal/modules/auth/domain/{auth.go,session_policy.go,session_policy_test.go}`
- `internal/modules/auth/application/{service.go,service_test.go,memory_repo.go}`
- `internal/modules/auth/security/{jwt.go,jwt_test.go}`
- `internal/modules/auth/transport/{http.go,middleware.go,middleware_test.go}`
- `internal/config/{config.go,config_test.go}` and `.env.example`
- `internal/platform/postgres/{platform_repos.go,runtime.go}` and `cmd/api/main.go`
- `migrations/platform/00006_bounded_auth_sessions.sql`
- `tests/postgres_session_security_test.go`
- `tevvit-mobile/lib/features/auth/data/datasources/auth_remote_data_source.dart`
- `PROJECT_STATUS.md`

Ownership terms and preserved-file boundaries are recorded in [`2026-12-14-session2-auth-file-ownership-agreement.md`](2026-12-14-session2-auth-file-ownership-agreement.md).

T-214 remains on hold. T-402 remains blocked pending founder acceptance. S2–S4 have not started.
