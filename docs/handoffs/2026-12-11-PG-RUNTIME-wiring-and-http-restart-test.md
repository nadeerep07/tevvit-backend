# Handoff: PG-RUNTIME — Production PostgreSQL Repository Wiring & HTTP Process-Restart Acceptance Test

- **Date**: 2026-12-11
- **Agent Roles**: `database-engineer`, `backend-engineer`, `architect`
- **Branch**: `tevvit-backend` (`feature/wave-2-foundation`)

## 1. Summary
Following the maintainer's **35/35** live PostgreSQL 17 operational pass (`5.925s`, `-race`), implemented all **14** real PostgreSQL repository/store adapters under `tevvit-backend/internal/platform/postgres/`, replaced production in-memory wiring in `cmd/api/main.go` and `cmd/worker/main.go`, and added `tests/postgres_http_acceptance_test.go` (`TestPGHTTP01_FullRepairShopWorkflowAndProcessRestart`) to verify real HTTP persistence, auth session rotation, and cross-tenant isolation across an actual API server and DB pool restart.

## 2. Persistence Coverage Matrix (All 14 Runtime Repositories)
| Domain / Store | Interface | PostgreSQL Adapter | Scope | Runtime Wired |
| :--- | :--- | :--- | :--- | :---: |
| Auth Users & Memberships | `authapp.UserRepository`, `orgapp.OwnerProvisioner`, `orgapp.MembershipDirectory` | `postgres.UserRepo` / `MembershipDirectory` | `platform` | **YES** |
| Auth Sessions | `authapp.SessionRepository` | `postgres.SessionRepo` (`FOR UPDATE` rotation) | `platform` | **YES** |
| Organizations | `orgapp.OrganizationRepository` | `postgres.OrganizationRepo` | `platform` | **YES** |
| Tenant Provisioning | `orgapp.TenantProvisioningPort` | `postgres.TenantProvisionerAdapter` | `platform` + `tenant_*` | **YES** |
| Subscriptions | `subapp.SubscriptionRepository` | `postgres.SubscriptionRepo` | `platform` | **YES** |
| Product Tours | `producttourapp.Repository` | `postgres.ProductTourRepo` | `platform` + `tenant_*` | **YES** |
| Customers | `custapp.CustomerRepository` | `postgres.CustomerRepo` (`WithTenantTx`) | `tenant_*` | **YES** |
| Service Categories | `woapp.ServiceCategoryRepository` | `postgres.ServiceCategoryRepo` (`WithTenantTx`) | `tenant_*` | **YES** |
| Work Orders & Sequences | `woapp.WorkOrderRepository` | `postgres.WorkOrderRepo` (`NextReferenceID`, `version` OCC) | `tenant_*` | **YES** |
| Inspections | `woapp.InspectionRepository` | `postgres.InspectionRepo` (`WithTenantTx`) | `tenant_*` | **YES** |
| Quotations | `woapp.QuotationRepository` | `postgres.QuotationRepo` (atomic versioning & superseding) | `tenant_*` | **YES** |
| Handovers | `woapp.HandoverRepository` | `postgres.HandoverRepo` (`WithTenantTx`) | `tenant_*` | **YES** |
| Payments | `payapp.PaymentRepository` | `postgres.PaymentRepo` (idempotent `ON CONFLICT DO NOTHING`) | `tenant_*` | **YES** |
| Tracking Tokens | `trackapp.TrackingRepository` | `postgres.TrackingRepo` (SHA-256 hash lookup) | `tenant_*` | **YES** |
| Notification Outbox | `outbox.OutboxStore` | `postgres.OutboxRepo` (`FOR UPDATE SKIP LOCKED`) | `tenant_*` | **YES (`cmd/worker`)** |

## 3. Verification Status & Remediation Log
- **Initial Maintainer Live Run (2026-12-11)**: `make test-integration` returned **35/36 PASS** (`5.665s`):
  - `TestPG01`–`TestPG16` (16/16), `TestPGOps01`–`TestPGOps17` (17/17), and 2 tenant context tests (2/2) **PASSED**.
  - `TestPGHTTP01_FullRepairShopWorkflowAndProcessRestart` **FAILED** at line 305 (`409 CATEGORY_CODE_EXISTS`, `request_id: ""`).
  - **Root Cause**: `tenant.Provisioner` seeds `{Name: "Home Appliances", Code: "APPLIANCES"}` by default (`provisioner.go:33`), and `service_categories` enforces `UNIQUE (name)` and `UNIQUE (code)`. The test attempted to create `"Home Appliances"` (`APPLIANCE`), legitimately triggering `409`. Secondary finding: `httpserver.NewRouterWithDeps` lacked `withRequestID` middleware, leaving `error.request_id` empty when callers omitted `X-Request-ID`.
  - **Remediation**: Updated `tests/postgres_http_acceptance_test.go` to verify seeded `APPLIANCES` exists, assert `409 CATEGORY_CODE_EXISTS` with non-empty `request_id` on duplicate creation, and create a uniquely named `Espresso Machines <suffix>` category (`201`). Added `withRequestID` middleware in `internal/platform/httpserver/server.go` + `request_id_test.go`.
- **Agent Sandbox Checks**: `gofmt -l .`, `go vet ./...`, `go vet -tags=integration ./tests/...`, `go test -race -count=1 ./...`, `go test -tags=integration -c ./tests`, `go build ./cmd/api`: **PASS**.
- **Maintainer Action Required (Live HTTP Restart Gate — PENDING RERUN)**:
  ```bash
  cd tevvit-backend
  make test-integration
  ```
  Expected coverage: **36/36 top-level tests PASS**.

## 4. Remaining Independent Gates (NOT Marked Passed)
- `TestPGHTTP01` live execution against `tevvit-postgres` (pending maintainer `make test-integration` run).
- WhatsApp Cloud API live delivery & webhook (`T-214` Stages 2–5).
- Cloudinary live upload verification (`T-303`).
- Founder brand asset sign-off (`T-208`).
- Wave 4 independent security & browser QA (`T-401`, `T-402`) and `T-309` (`track.tevvit.com` public web UI).
