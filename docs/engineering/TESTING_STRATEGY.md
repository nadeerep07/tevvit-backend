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

## 2. Web Testing (`apps/shop-web`, `apps/super-admin`)
- **Component & Form Tests (Vitest + Testing Library)**: Zod validation, role-gated rendering, dynamic tenant CSS token application.
- **End-to-End & Responsive Tests (Playwright)**: Critical flows (login -> register work order -> inspect -> quote -> manual approve -> pay -> handover -> close) verified at `390px`, `768px`, `1280px`, and `1440px`.

## 3. Flutter Testing (`apps/mobile`)
- **Unit & Serialization Tests**: Unknown JSON field & unknown enum tolerance, semantic version comparison, AED `dirham_symbol` vs non-AED currency formatting.
- **BLoC Tests (`bloc_test`)**: Auth, org switching, work order transitions, offline error handling.
- **Widget & Integration Tests**: Responsive layouts on small phone and tablet viewports.
