# Testing Strategy

Tevvit enforces automated verification across all layers. No feature may be marked `Tested` or `DONE` without actually executing the required tests and recording the results.

## 1. Backend Testing (`backend/`)
- **Unit & Domain Invariant Tests**: Pure Go tests for work order state machine, quotation versioning, money math, reference ID formatting, and WhatsApp 11-point validation.
- **HTTP Integration Tests (`httptest`)**: Middleware chain (auth, CSRF, RBAC, rate limit, error envelope, idempotency).
- **Database & Tenant Isolation Tests (`testcontainers-go` + PostgreSQL 17)**:
  - Cross-tenant read/write denial (`Shop A` vs `Shop B`).
  - Concurrent `pgxpool` multi-tenant load verifying zero `search_path` leakage.
  - 50-goroutine concurrent work order creation verifying unique atomic reference IDs.
  - Forward migration tests against populated tenant schemas.
- **Contract Tests**: Validate OpenAPI v1 syntax and response schema compliance.
- **Route/Contract Synchronization**: `go test ./internal/platform/httpserver` checks that every `mux.Handle` route in `server.go` has an OpenAPI path and that documented methods are mounted. Run `ruby -e 'require "yaml"; YAML.load_file("contracts/openapi/openapi.v1.yaml")'` to check YAML parsing.

## 2. Web Testing (`apps/shop-web`, `apps/super-admin`)
- **Component & Form Tests (Vitest + Testing Library)**: Zod validation, role-gated rendering, dynamic tenant CSS token application.
- **End-to-End & Responsive Tests (Playwright)**: Critical flows (login -> register work order -> inspect -> quote -> manual approve -> pay -> handover -> close) verified at `390px`, `768px`, `1280px`, and `1440px`.
- **Permanent T-402 Runner**: `tevvit-web/apps/shop-web/e2e/README.md` documents three app ports, isolated `tevvit_t402`, local fixtures, artifacts, and Node 22 CLI workaround. Keep the browser apps and API on `localhost` for same-site refresh cookies; the isolated API CORS allowlist supports both local hostname forms. Browser mutations cover intake through closure and authenticated API reads verify persisted state. Current live execution: 15/15 Playwright passed, zero skipped; E2E typecheck has zero errors. Isolated PostgreSQL integration passed 45/45; full Go race suite passed; Flutter analyze is clean and Flutter tests passed 54/54. Founder acceptance remains required.
- Keep Next.js dev manifests in each app's `.next-dev/` output; production builds use `.next/`. Shop's localhost service worker must not cache mutable `/_next/static/` development chunks. The targeted stale-service-worker regression and concurrent build/dev verification are recorded in `2026-12-14-T402-frontend-runtime-crash-remediation.md`.
- The Shop product-tour provider depends on `@tevvit/ui/product-tour.css`; import it from the root app layout and retain browser coverage asserting computed overlay/tooltip styles so the onboarding tour cannot silently render as unstyled page content. The screenshot follow-up regression passed 1/1 on 2026-12-14.
- Introductory tours are offered in a first-login choice card rather than auto-started. Keep regression coverage for Start, Mark as done (`COMPLETED` persistence), Maybe later (session-only dismissal), and the persistent Help entry's start/mark-done choices. Current implementation and verification are recorded in `2026-12-14-T402-tour-first-login-choice.md`.
- Run T-402 PostgreSQL integration tests only with the isolated `TEVVIT_TEST_DATABASE_URL` on port `55432` (example in the E2E README). `make test-integration` defaults to `tevvit_dev` and must not be used for this disposable acceptance run.

## 3. Flutter Testing (`apps/mobile`)
- **Unit & Serialization Tests**: Unknown JSON field & unknown enum tolerance, semantic version comparison, AED `dirham_symbol` vs non-AED currency formatting.
- **BLoC Tests (`bloc_test`)**: Auth, org switching, work order transitions, offline error handling.
- **Widget & Integration Tests**: Responsive layouts on small phone and tablet viewports.
