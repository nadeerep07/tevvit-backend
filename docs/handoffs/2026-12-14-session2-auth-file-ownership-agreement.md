# Session 2 Authentication File Ownership Agreement

**Date:** 2026-12-14
**Scope:** Stage S1 secure server-side session lifecycle

## Ownership

- Session 2 owns authentication and session security implementation, including `internal/modules/auth/**`, auth-specific configuration and wiring, `platform.sessions` schema evolution, authentication transport behavior, and the session-related OpenAPI additions required by this work.
- Session 1 owns T-506 manual SaaS billing and commercial product functionality. It must not edit the auth/session files above as part of T-506. Session 2 must not edit billing or other commercial product implementation files.
- Existing uncommitted changes in all repositories remain owned by their current author. This agreement does not authorize overwriting or reverting them.

## Shared boundary

Before editing, Session 2 inspected current diffs in `contracts/openapi/openapi.v1.yaml`, `internal/modules/auth/**`, `internal/config/config.go`, `internal/platform/postgres/platform_repos.go`, and `migrations/platform/**`. The OpenAPI contract already has unrelated uncommitted changes; Session 2 will make only additive auth-session edits and preserve those changes. No auth implementation, session repository, or platform migration edits were present in the inspected baseline.

Session 2 may allocate the next platform migration after checking the migration registry and filesystem immediately before creation. Migration changes are expand-only and will be verified only on a disposable isolated database. `tevvit_dev` is out of scope.

## Coordination

If Session 1 needs any auth/session-owned file, it will request coordination before editing. Contract and migration changes remain backward-compatible and additive; Session 2 will report their exact paths and semantics in the S1 handoff.
