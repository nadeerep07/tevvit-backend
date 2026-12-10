# Tevvit Platform — Project Status

> **Last Updated**: 2026-12-10 (Day 1 — Restructured into 3 Independent Repositories per ADR-0017 & ADR-0018)
> **Status Scale**: `Designed` -> `Scaffolded` -> `Implemented` -> `Integrated` -> `Tested` -> `Deployed` -> `Accepted`

## 1. Current Phase

- **Active Phase**: **Wave 0 & Wave 1 Complete** (including restructure into `tevvit-backend`, `tevvit-web`, and `tevvit-mobile` with independent `owner-admin` app).
- **Next Phase**: **Wave 2 (Shared Foundations)** — Tenant provisioner (`T-201`), Auth/RBAC (`T-202`), Full OpenAPI v1 schemas (`T-204`), Stitch UI extraction (`T-205`, now unblocked by uploaded Stitch exports!), and Flutter Auth/Theme (`T-206`).

## 2. Repository & Application Status

| Repository / Component | Status | Notes |
| :--- | :--- | :--- |
| **`tevvit-backend/`** (Go API, Worker, Migrate, Migrations, OpenAPI v1, Production Deploy) | `Scaffolded` & **Verified** | Go module `github.com/tevvit/tevvit-backend`, compiles & passes `gofmt`, `go vet`, `go test -race` (7/7 tests), 4-domain Nginx & prod compose ready |
| **`tevvit-web/apps/shop-web`** (`app.tevvit.com`, `:3000`, PWA) | `Scaffolded` | Next.js standalone, PWA manifest, Dockerfile, shared packages |
| **`tevvit-web/apps/owner-admin`** (`owner.tevvit.com`, `:3001`) | `Scaffolded` | Extracted independent Next.js app (ADR-0018), Dockerfile, dynamic tenant branding |
| **`tevvit-web/apps/super-admin`** (`admin.tevvit.com`, `:3002`) | `Scaffolded` | Isolated Tevvit-branded Next.js app, Dockerfile, separate auth scope |
| **`tevvit-web/packages/*`** (7 shared packages) | `Scaffolded` | `ui`, `design-tokens`, `api-client`, `auth`, `validation`, `shared-types`, `config` + `turbo.json` + `contracts.lock.json` |
| **`tevvit-mobile/`** (Flutter Android & iOS) | `Scaffolded` | Independent Flutter repo, `flutter_bloc`, `responsive_sizer`, `dirham_symbol`, `.fvmrc`, `contracts.lock.json`, CI |
| **Canonical Docs & 18 ADRs** (`tevvit-backend/docs/` synced to `docs/`) | `Designed` | Includes ADR-0017 (3 repos) & ADR-0018 (independent owner-admin) + `scripts/sync-workspace-docs.sh` |
| **Antigravity Multi-Agent Setup** (`.agents/`) | `Implemented` | 15 agent specs, 10 rules, 14 skills updated to 3-repo paths |

## 3. Source Assets & Environment Blockers

| Item | Status / Impact | Action |
| :--- | :--- | :--- |
| Google Stitch Exports (`references/stitch-designs/stitch_tevvit_service_operations_platform/`) | **RECEIVED** | 27 screen folders + `tevvit_design_system.md` present; unblocks `T-205`! |
| Official Tevvit Brand Logos (`assets/brand/`) | **Pending Upload** | Founder to drop official SVG/PNG logos & PWA icons |
| Independent Git repo initialization (`.git` creation blocked in sandbox) | **Pending Local Run** | Run `./scripts/init-git-repos.sh` once locally |
| `pnpm install`, `flutter pub get/analyze/test`, `docker compose up` | **Blocked in Offline Sandbox** | Run locally on networked workstation |

## 4. Verification & Test Results

| Check | Status | Details |
| :--- | :--- | :--- |
| `tevvit-backend`: `gofmt`, `go vet ./...`, `go test -race -v ./...` | **PASS** | 7/7 tests passed after module path migration |
| `tevvit-backend`: `go build` (`cmd/api`, `cmd/worker`, `cmd/migrate`) | **PASS** | All 3 binaries compiled cleanly |
| Cross-repo isolation check (zero `../tevvit-*` code imports) | **PASS** | Verified across `tevvit-backend`, `tevvit-web`, `tevvit-mobile` |
| JSON configs & contract locks (`package.json`, `tsconfig.json`, `turbo.json`, `contracts.lock.json`, `manifest.webmanifest`) | **PASS** | All parsed cleanly |
| `tevvit-web`: `pnpm install`, `pnpm typecheck`, `pnpm build` (all 3 Next.js apps) | **PASS** | `shop-web`, `owner-admin`, `super-admin` typechecked & built cleanly (`Next.js 15.5.29`) |
| `tevvit-mobile`: `flutter pub get`, `flutter analyze`, `flutter test` | **PASS** | Fixed `dirham_symbol: ^0.5.3`; 0 analyzer issues; 2/2 tests passed |
| Docker Compose / Live Postgres migrations | **Not Run (Sandbox)** | `docker` daemon not accessible inside sandbox |

## 5. Timestamped Code Change Log

| Date & Time (IST) | Repository | Change Summary |
| :--- | :--- | :--- |
| `2026-12-10 15:25` | Initial Monorepo | Created full Tevvit foundation: docs, 16 ADRs, 15 agents, 10 rules, 14 skills, Go backend, Next.js apps, Flutter app, Docker, CI |
| `2026-12-10 15:44` | `tevvit-backend`, `tevvit-web`, `tevvit-mobile` | Restructured into 3 independent Git repositories (ADR-0017) and extracted `apps/owner-admin` on port 3001 (ADR-0018); added EC2 prod deploy & 4-domain Nginx |
| `2026-12-10 15:54` | `tevvit-web`, `tevvit-mobile` | Fixed `dirham_symbol` constraint (`^0.5.3`), Flutter 3.47+ analyzer deprecation notices, and missing `@tevvit/*` deps in `shop-web`/`super-admin`; verified `pnpm typecheck/build`, `flutter analyze/test`, `go vet/test -race` |
| `2026-12-10 15:57` | `tevvit-backend`, `tevvit-web`, `tevvit-mobile` | Version-controlled all remaining parent files (`.agents/`, `references/stitch-designs/`, `assets/`, `scripts/`, workspace `.md` templates) inside the 3 repos; added timestamped code-change logging rule |
| `2026-12-10 16:58` | `tevvit-web`, `tevvit-mobile`, `tevvit-backend` | Integrated official 4-layer Tevvit brand motion system (`viewBox 0 0 240 192`, 1650ms splash, 2200ms loader) into `@tevvit/design-tokens`, `@tevvit/ui`, all 3 Next.js apps, and `tevvit-mobile` (`flutter_svg`, `AnimationController`, `SplashCubit`, reduced-motion, unique SVG IDs); authored `MOTION_DESIGN_SYSTEM.md`; verified with Vitest, Next.js builds, `flutter analyze`, and 7/7 Flutter tests |
| `2026-12-10 17:02` | `tevvit-mobile` | Generated native iOS (`ios/Runner.xcodeproj`, `Info.plist`) and Android (`android/app/build.gradle.kts`, `AndroidManifest.xml`) projects via `flutter create`; configured bundle ID / `applicationId` to `com.tevvit.app` and display name to `Tevvit`; verified `flutter analyze` & tests |
| `2026-12-10 17:11` | `tevvit-mobile`, `tevvit-web` | Updated `SplashPage` (Flutter) & `TevvitSplash` (Web) to match approved Stitch splash background (`#4F46E5` + 20% geometric T/V SVG overlay, lowercase `tevvit` wordmark, `#E2DFFF` tagline, `Service Operations Platform` footer) and set native iOS/Android launch screens to `#4F46E5` |
| `2026-12-10 17:12` | `tevvit-mobile`, `tevvit-web` | Removed `"Make better happen."` tagline caption from Flutter `SplashPage` and default Web `TevvitSplash` |
| `2026-12-10 17:13` | `tevvit-mobile`, `tevvit-web` | Tightened splash symbol-to-wordmark gap (`24px` → `10px`) in Flutter `SplashPage` and Web `TevvitSplash` to account for SVG bottom viewBox margin (`y=175.8/192`) |
| `2026-12-10 17:16` | `tevvit-mobile`, `tevvit-web` | Increased 4-layer splash convergence travel (`wing-left`, `ribbon-top-right`, `ribbon-twist-core`, `ribbon-v-base`) with unclipped overflow and added synced wordmark reveal transition on Flutter `SplashPage` |
| `2026-12-10 17:34` | `tevvit-backend`, `tevvit-web`, `tevvit-mobile` | Implemented reusable Role-Based Product Tour & Coach Marks foundation: Go `producttour` module + SQL migrations + OpenAPI v1 endpoints, zero-dependency React `@tevvit/ui` spotlight/tooltip/provider + `@tevvit/api-client`, Flutter `TevvitSpotlightOverlay` + `TevvitTourTooltip` + `ProductTourCubit`, `manage-product-tour` skill, docs & rules; verified all Go, Vitest, TypeScript, and Flutter tests |
