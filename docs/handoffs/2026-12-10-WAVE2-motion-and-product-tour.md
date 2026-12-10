# Handoff: WAVE2-FOUNDATION — Official Brand Motion, Native Mobile Setup & Product Tour System

- **Date**: 2026-12-10
- **Task IDs**: `T-207`, `T-209`, `T-210`, `T-211`
- **Agent Roles**: `design-system-engineer`, `flutter-engineer`, `shop-web-engineer`, `backend-engineer`, `database-engineer`, `api-contract-engineer`
- **Branches**:
  - `tevvit-backend`: `feature/wave-2-foundation`
  - `tevvit-web`: `feature/wave-2-design-system`
  - `tevvit-mobile`: `feature/wave-2-auth-theme`

## 1. Summary
Completed the official 4-layer Tevvit brand motion system (`viewBox 0 0 240 192`, 1650ms splash, 2200ms looping loader), generated native iOS & Android projects in `tevvit-mobile` (`com.tevvit.app`), aligned Web & Flutter splash screens to the approved Stitch splash design, and implemented the reusable role-based Product Tour & Coach Marks foundation across `tevvit-backend`, `tevvit-web`, and `tevvit-mobile`.

## 2. Implemented Functionality
- **Brand Motion (`T-207`)**:
  - Verified 4-layer vector geometry against `assets/brand/tevvit_brand_symbol.png` and removed duplicate SVG groups from raw exports.
  - Built shared React components (`TevvitLogo`, `TevvitSplash`, `TevvitLoader`, `LoadingOverlay`, `LoadingButton`, `tevvit-motion.css`) with per-instance `useId()` SVG IDs and reduced-motion support, wired into `shop-web`, `owner-admin`, and `super-admin`.
  - Built Flutter `TevvitSymbolAnimation` (`AnimationController`, zero per-frame BLoC emissions), `lib/core/widgets/brand/*`, native `#4F46E5` launch screens, and concurrent `SplashCubit` + Stitch geometric `SplashPage`.
- **Product Tour & Coach Marks (`T-209`, `T-210`, `T-211`)**:
  - Backend `internal/modules/producttour/` (`domain`, `application`, `transport`) + `00002_product_tour_progress.sql` (tenant) + `00002_platform_product_tour_progress.sql` (platform) + OpenAPI v1 `/api/v1/product-tours/progress` & `PUT /api/v1/product-tours/{tourId}/progress`.
  - Web shared `@tevvit/ui/src/product-tour/` (`ProductTourProvider`, `ProductTourSpotlight`, `ProductTourTooltip`, `ProductTourProgress`, `ProductTourTarget`) + `@tevvit/api-client` methods + empty app registries ready for Wave 3 screens.
  - Flutter `lib/core/product_tour/` (`TevvitTourTargetRegistry`, `TevvitSpotlightOverlay`, `TevvitTourTooltip`, `TevvitTourTarget`) + `ProductTourCubit`.

## 3. Verification Executed
- `tevvit-backend`: `gofmt`, `go vet ./...`, `go test -race -v ./...` -> **10/10 tests PASS**.
- `tevvit-web`: `pnpm --filter @tevvit/ui test` -> **4/4 Vitest PASS**; `pnpm typecheck` -> **PASS** (all 3 Next.js apps).
- `tevvit-mobile`: `flutter analyze` -> **0 issues**; `flutter test` -> **8/8 tests PASS**; `flutter build ios --simulator --debug` -> **Built Runner.app**.

## 4. Next Ready Tasks (After Break)
- `T-201` (`database-engineer`): Automated tenant schema provisioner & fleet migrator (`cmd/migrate`).
- `T-202` (`backend-engineer`): Argon2id auth, JWT + rotating refresh sessions, CSRF, RBAC middleware + PostgreSQL wiring for `producttour`.
- `T-204` (`api-contract-engineer`): Full OpenAPI v1 schemas for Auth, Organizations, Customers, Work Orders.
- `T-205` (`design-system-engineer`): Extract full Stitch UI primitives from `references/stitch-designs/`.
- `T-206` (`flutter-engineer`): Flutter login screen (`tevvit_mobile_login`), auth BLoC, `flutter_secure_storage`, GoRouter, dynamic theme.
