# Technology Stack Specification

## 1. Backend Stack (`backend/`)

| Layer | Technology | Role |
| :--- | :--- | :--- |
| Language | Go (`1.24+`, verified `1.27.0`) | High-concurrency, statically typed backend |
| HTTP Router | `go-chi/chi/v5` (planned) + stdlib `net/http` | Lightweight composable middleware & routing |
| Database | PostgreSQL 17 | Authoritative relational store + JSONB + job queue |
| DB Driver | `jackc/pgx/v5` + `pgxpool` | High-performance native PostgreSQL driver |
| SQL Codegen | `sqlc` | Compile-time type-safe SQL without heavyweight ORMs |
| Migrations | `pressly/goose` | Versioned SQL migrations (`platform/` and `tenant/`) |
| Background Jobs | `riverqueue/river` | Transactional PostgreSQL-backed job queue |
| Logging | Go stdlib `log/slog` | Structured JSON logging with secret redaction |
| Passwords | `golang.org/x/crypto/argon2` (Argon2id) | Memory-hard password hashing |
| Storage | AWS SDK for Go v2 (`s3`) | Private presigned uploads & lifecycle management |
| Testing | `testing`, `net/http/httptest`, `testcontainers-go`, `testify` | Unit, HTTP, and real-Postgres integration/isolation tests |
| Quality | `gofmt`, `go vet`, `golangci-lint`, `govulncheck` | Formatting, static analysis, vulnerability checks |

## 2. Web Stack (`apps/shop-web/`, `apps/super-admin/`, `packages/*`)

| Layer | Technology | Role |
| :--- | :--- | :--- |
| Framework | Next.js (App Router) + React 19 | SSR/CSR responsive web apps + PWA |
| Language | TypeScript (strict mode) | End-to-end type safety |
| Styling | Tailwind CSS + custom Stitch tokens + shadcn/ui primitives | Preserves approved Tevvit/Stitch design language |
| Server State | TanStack Query | Caching, invalidation, optimistic UX where safe |
| Data Tables | TanStack Table | Sortable/filterable work order & admin tables |
| Forms & Validation | React Hook Form + Zod | Accessible, schema-validated forms |
| Local UI State | Zustand | Strictly local UI state (sidebar, modal, filters) |
| Charts | Recharts | Owner & Super Admin KPI visualizations |
| Testing | Vitest + Playwright | Component, unit, responsive, and E2E tests |
| Workspace | pnpm (`10.22.0`) | Fast monorepo package management |

## 3. Mobile Stack (`apps/mobile/`)

| Layer | Technology | Role |
| :--- | :--- | :--- |
| Framework | Flutter & Dart (Stable, FVM-managed) | Native Android & iOS built in parallel |
| State Management | `flutter_bloc` (BLoC / Cubit) + `equatable` | Predictable, testable state transitions |
| Responsive UI | `responsive_sizer` + `LayoutBuilder` + SafeArea | Adaptive phone/tablet layouts with readable text |
| UAE Currency | `dirham_symbol` | Official AED symbol rendering (AED only) |
| Networking | `dio` + OpenAPI-aligned DTOs (`freezed`, `json_serializable`) | Interceptors, token refresh, backward-compatible parsing |
| Navigation & DI | `go_router` + `get_it` | Deep linking, route guards, composition root |
| Security & Storage | `flutter_secure_storage`, `shared_preferences` (non-sensitive only) | Hardware-backed Keychain/Keystore token storage |
| Platform Services | `firebase_messaging`, `firebase_crashlytics`, `image_picker`, `cached_network_image`, `connectivity_plus`, `package_info_plus` | Push, crash reporting, photos, version checks |
| Testing | `flutter_test`, `bloc_test`, `integration_test` | Unit, BLoC, widget, and integration tests |
