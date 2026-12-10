# Authoritative Multi-Agent Work Breakdown (`WORK_BREAKDOWN.md`)

> This is the **single authoritative backlog** for Tevvit Phase 1. Do not create conflicting task lists elsewhere.
> **Statuses**: `BACKLOG` | `READY` | `IN_PROGRESS` | `BLOCKED` | `IN_REVIEW` | `TESTING` | `DONE`

## Wave 0 — Documentation & Architecture Foundation

| Task ID | Title | Assigned Agent | Owned Paths | Dependencies | Complexity | Priority | Status |
| :--- | :--- | :--- | :--- | :--- | :---: | :---: | :---: |
| `T-001` | Consolidate PRD, Phase 1 Scope, Business Rules & Acceptance Criteria | `product-manager` | `docs/product/` | None | M | P0 | `DONE` |
| `T-002` | Establish System Architecture, 16 ADRs & Database Blueprint | `architect` | `docs/architecture/`, `docs/decisions/` | None | L | P0 | `DONE` |
| `T-003` | Author OpenAPI v1 Core Contract Foundation | `api-contract-engineer` | `tevvit-backend/contracts/openapi/` | `T-001`, `T-002` | M | P0 | `DONE` |
| `T-004` | Establish Security Standards, Threat Model & Isolation Test Plan | `security-engineer` | `docs/security/` | `T-002` | M | P0 | `DONE` |
| `T-005` | Extract Brand & Stitch Design Tokens Foundation | `design-system-engineer` | `tevvit-web/packages/design-tokens/`, `docs/engineering/DESIGN_SYSTEM.md` | `T-001` | M | P0 | `DONE` |

## Wave 1 — Project Foundation & Scaffolding

| Task ID | Title | Assigned Agent | Owned Paths | Dependencies | Complexity | Priority | Status |
| :--- | :--- | :--- | :--- | :--- | :---: | :---: | :---: |
| `T-101` | Scaffold Go Backend (`cmd/api`, `cmd/worker`, `cmd/migrate`, health, tenant tx helper, mocks) | `backend-engineer` | `backend/` | `T-002` | M | P0 | `DONE` |
| `T-102` | Author Initial Platform & Tenant SQL Migrations + Postgres Init Roles | `database-engineer` | `tevvit-backend/migrations/`, `tevvit-backend/infrastructure/docker/postgres-init.sql` | `T-002` | M | P0 | `DONE` |
| `T-103` | Scaffold Shop Web PWA (`apps/shop-web`) & Super Admin (`apps/super-admin`) + Shared Packages | `shop-web-engineer` | `tevvit-web/apps/shop-web/`, `tevvit-web/apps/super-admin/`, `tevvit-web/packages/*` | `T-005` | M | P0 | `DONE` |
| `T-104` | Scaffold Flutter Mobile App (`apps/mobile`) with BLoC, Responsive Sizer & Dirham Symbol | `flutter-engineer` | `tevvit-mobile/` | `T-002`, `T-005` | M | P0 | `DONE` |
| `T-105` | Configure Docker Compose, Nginx Template, Makefile & GitHub Actions CI | `devops-engineer` | `docker-compose.yml`, `tevvit-backend/infrastructure/`, `.github/workflows/`, `Makefile` | `T-101` | M | P0 | `DONE` |

## Wave 2 — Shared Foundations (Next Active Wave)

| Task ID | Title | Assigned Agent | Owned Paths | Dependencies | Complexity | Priority | Status |
| :--- | :--- | :--- | :--- | :--- | :---: | :---: | :---: |
| `T-201` | Implement Automated Tenant Schema Provisioner & Fleet Migrator (`cmd/migrate`) | `database-engineer` | `tevvit-backend/migrations/`, `tevvit-backend/cmd/migrate/`, `tevvit-backend/internal/platform/tenant/` | `T-102` | L | P0 | `READY` |
| `T-202` | Implement Argon2id Auth, Short-Lived JWT, Rotating Refresh Sessions, CSRF & RBAC Middleware | `backend-engineer` | `tevvit-backend/internal/modules/auth/`, `tevvit-backend/internal/platform/httpserver/` | `T-101`, `T-102` | L | P0 | `READY` |
| `T-203` | Implement Organization Onboarding, Branding API, Feature Entitlements & Atomic Reference ID Generator | `backend-engineer` | `tevvit-backend/internal/modules/organizations/`, `tevvit-backend/internal/modules/subscriptions/` | `T-201`, `T-202` | L | P0 | `BACKLOG` |
| `T-204` | Expand OpenAPI v1 Full Schemas & Generate Typed Web/Flutter Client Contracts | `api-contract-engineer` | `tevvit-backend/contracts/openapi/`, `tevvit-web/packages/api-client/` | `T-003` | M | P0 | `READY` |
| `T-205` | Build Shared Stitch UI Component Library (Curved Sidebar, Mobile Nav, Tables, Cards, ThemeProvider) | `design-system-engineer` | `tevvit-web/packages/ui/`, `tevvit-web/packages/design-tokens/` | `T-005`, `T-103` | L | P0 | `BLOCKED` *(Awaiting Stitch HTML exports & brand assets for final visual parity; baseline tokens ready)* |
| `T-206` | Implement Flutter Auth, Secure Storage, Dynamic Theme Extension & App Version Check | `flutter-engineer` | `tevvit-mobile/lib/core/`, `tevvit-mobile/lib/features/auth/` | `T-104`, `T-204` | M | P0 | `READY` |
| `T-207` | Integrate Official Tevvit 4-Layer Brand Motion System across `tevvit-web` & `tevvit-mobile` | `design-system-engineer`, `flutter-engineer`, `shop-web-engineer` | `tevvit-web/packages/ui/`, `tevvit-web/packages/design-tokens/`, `tevvit-mobile/lib/core/animation/`, `tevvit-mobile/lib/features/splash/` | `T-103`, `T-104` | M | P0 | `IN_REVIEW` *(Implemented & unit-tested; pending independent QA sign-off)* |
| `T-208` | Independent QA Verification of Brand Motion Fidelity, Multi-Instance SVG Isolation, Reduced Motion & Splash Startup | `qa-engineer` | `docs/handoffs/` | `T-207` | S | P1 | `READY` |
| `T-209` | Build Product Tour Persistence Module, Migrations & OpenAPI v1 Endpoints (`producttour`) | `backend-engineer`, `database-engineer`, `api-contract-engineer` | `tevvit-backend/internal/modules/producttour/`, `tevvit-backend/migrations/`, `tevvit-backend/contracts/` | `T-101`, `T-102` | M | P1 | `IN_REVIEW` *(Foundation implemented & unit-tested; Postgres repository wiring completes in T-201/T-202)* |
| `T-210` | Build Shared Web Product Tour Engine (`@tevvit/ui/src/product-tour`) & App Registries | `design-system-engineer`, `shop-web-engineer`, `owner-admin-engineer` | `tevvit-web/packages/ui/src/product-tour/`, `tevvit-web/apps/*/src/features/product-tour/` | `T-103` | M | P1 | `IN_REVIEW` *(Foundation implemented & unit-tested; screen steps added in Wave 3)* |
| `T-211` | Build Shared Flutter Product Tour Engine (`lib/core/product_tour`, `ProductTourCubit`) | `flutter-engineer` | `tevvit-mobile/lib/core/product_tour/`, `tevvit-mobile/lib/features/product_tour/` | `T-104` | M | P1 | `IN_REVIEW` *(Foundation implemented & unit-tested; screen steps added in Wave 3)* |
| `T-212` | Independent QA Verification of Role-Based Product Tours, Tenant Isolation & Accessibility | `qa-engineer` | `docs/handoffs/` | `T-209`, `T-210`, `T-211`, `T-304`, `T-307` | M | P1 | `BACKLOG` |

## Wave 3 — Core Product Modules (Parallel Workstreams)

| Task ID | Title | Assigned Agent | Owned Paths | Dependencies | Complexity | Priority | Status |
| :--- | :--- | :--- | :--- | :--- | :---: | :---: | :---: |
| `T-301` | Implement Customers, Service Categories & Work Order State Machine Backend | `backend-engineer` | `tevvit-backend/internal/modules/customers/`, `tevvit-backend/internal/modules/workorders/` | `T-203` | XL | P0 | `BACKLOG` |
| `T-302` | Implement Inspections, Versioned Quotations, Payments & Handover Backend | `backend-engineer` | `tevvit-backend/internal/modules/workorders/`, `tevvit-backend/internal/modules/payments/` | `T-301` | XL | P0 | `BACKLOG` |
| `T-303` | Implement Private S3 Presigned Uploads & WhatsApp Cloud API + Signed Webhook Worker | `integration-engineer` | `tevvit-backend/internal/platform/integrations/`, `tevvit-backend/cmd/worker/` | `T-302` | L | P0 | `BACKLOG` |
| `T-304` | Build Shop Web Operational Flows (Intake, List/Filter, Inspection, Quote, Payment, Handover, PWA) | `shop-web-engineer` | `tevvit-web/apps/shop-web/src/features/operations/` | `T-204`, `T-205` | XL | P0 | `BACKLOG` |
| `T-305` | Build Shop Owner Admin Routes (Dashboard, Staff, Roles, Categories, Branding, WhatsApp, Audit, Exports) | `owner-admin-engineer` | `tevvit-web/apps/owner-admin/`, `tevvit-web/apps/owner-admin/src/app/` | `T-204`, `T-205` | L | P0 | `BACKLOG` |
| `T-306` | Build Tevvit Super Admin App (Onboarding, Custom Subscriptions, Manual Billing, Entitlements, App Versions) | `super-admin-engineer` | `tevvit-web/apps/super-admin/` | `T-204`, `T-205` | L | P0 | `BACKLOG` |
| `T-307` | Build Flutter Operational Screens (Dashboard, Intake, Work Orders, Inspection, Quote, Payment, Handover) | `flutter-engineer` | `tevvit-mobile/lib/features/` | `T-206`, `T-204` | XL | P0 | `BACKLOG` |

## Wave 4 — Integration, Security & Release Verification

| Task ID | Title | Assigned Agent | Owned Paths | Dependencies | Complexity | Priority | Status |
| :--- | :--- | :--- | :--- | :--- | :---: | :---: | :---: |
| `T-401` | Execute Tenant Isolation, Concurrency, Webhook & RBAC Security Test Suite | `security-engineer` | `tevvit-backend/tests/`, `docs/security/` | `T-301`, `T-302`, `T-303` | L | P0 | `BACKLOG` |
| `T-402` | End-to-End Integration, Responsive PWA (`390px`–`1440px`), Flutter & Compatibility Verification | `qa-engineer` | `tevvit-web/apps/shop-web/e2e/`, `docs/handoffs/` | `T-304`, `T-305`, `T-306`, `T-307` | L | P0 | `BACKLOG` |
| `T-403` | Backup/Restore Drill, Staging Readiness & Release Sign-Off Documentation | `devops-engineer` | `docs/operations/`, `PROJECT_STATUS.md` | `T-401`, `T-402` | M | P0 | `BACKLOG` |
