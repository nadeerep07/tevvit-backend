# Tevvit Phase C Handoff — 19A Auth & Recovery, Stitch Mobile Workspace, PWA, Cloudinary Photos & Flutter Parity

- **Date / Time**: 2026-12-12 20:54 IST
- **Scope Completed**: Phase C (`T-503`, `T-504`, `T-505` + P0 `19A` Authentication, Password Management & Account Recovery) across `tevvit-backend/`, `tevvit-web/`, and `tevvit-mobile/`
- **Checkpoint Status**: **QA Verified — Awaiting Founder Phase C Acceptance (Phase D remains on HOLD)**

---

## 1. Summary of Completed Work

### Backend (`tevvit-backend/`, OpenAPI `v1.2.0`)
- **`19A` Mandatory Password Change Enforcement**:
  - `RequirePasswordChanged` middleware enforces HTTP `403 PASSWORD_CHANGE_REQUIRED` across protected tenant & platform endpoints until `POST /api/v1/auth/change-password` succeeds (`platform.users.must_change_password` cleared and active session families rotated/revoked).
- **Account Recovery & CLI Recovery**:
  - Added `GET /api/v1/auth/recovery-config`, `POST /api/v1/auth/forgot-password`, `POST /api/v1/auth/reset-password` (opaque SHA-256 hashed reset token in `platform.password_reset_tokens`, 15m TTL, email-enumeration safe responses, active session revocation on reset).
  - Added out-of-band Platform Admin CLI recovery tool in `cmd/platform-recover`.
- **Staff Credential Reset (`Business Admin` -> Staff)**:
  - `POST /api/v1/organization/staff/{user_id}/reset-password` issues a one-time temporary password, sets `must_change_password = true`, enforces rank rules (Managers cannot reset Owners), and revokes active sessions of the target staff account.
- **Media, Tracking Links & Outbox Notifications**:
  - Mounted `POST /api/v1/work-orders/{id}/attachments/presign`, `POST .../confirm`, `GET .../attachments`, `DELETE .../attachments/{asset_id}`, and `POST/DELETE /api/v1/work-orders/{id}/tracking-link`.
  - Updated `ListByOrganization` in `internal/platform/postgres/outbox_repo.go` and `internal/modules/notifications/application/service.go` so `status=FAILED` returns both `FAILED` and `DEAD_LETTER` records matching `failed_count`.
  - Fixed `TestPGPhaseC04` in `tests/postgres_phase_c_integration_test.go` (`category_id` payload key and `public_id` returned from presign).

### Web (`tevvit-web/`)
- **`@tevvit/api-client` & `@tevvit/ui`**:
  - Added typed media presign/confirm/attachment DTOs, tracking link create/rotate/revoke methods, shared `<PasswordInput>`, `<SetNewPasswordCard>`, `<ForgotPasswordDialog>`, and `<AccountSecurityView>`.
  - Fixed `.tevvit-tour-ring` / `.tevvit-tour-overlay` viewport clamping in `packages/ui/src/product-tour/product-tour-provider.tsx` and `product-tour.css` (eliminated `424px > 412px` overflow when auto-launching tour on edge-to-edge mobile headers) and added `.tevvit-toast-viewport.tevvit-toast-bottom` clearance above the mobile bottom navigation in `toast.tsx` / `tevvit-ui.css`.
- **`Tevvit HQ` (`apps/super-admin`, `:3002`) & `Tevvit Business` (`apps/owner-admin`, `:3001`)**:
  - Added `/reset-password` routes, wired `<PasswordInput>` & `<ForgotPasswordDialog>` on login, enforced non-dismissible `<SetNewPasswordCard>` inside session gates (removing dismissible `Later`), added `My Account` (`account` nav tab), and wired one-time staff password reset + `Password Reset Required` badge in Tevvit Business.
- **`Tevvit Workspace` (`apps/shop-web`, `:3000`)**:
  - **Mobile Login**: Added Stitch architectural SVG hero, `Welcome back`, `<PasswordInput>`, `Forgot password?`, `/reset-password`, and strict `<SetNewPasswordCard>` lock.
  - **Stitch Mobile Dashboard & Navigation**: Implemented `MobileHomeDashboard` (curved branded header, org-local date/greeting, 2×2 KPI tiles, conditional failed-notification retry card, recent Stitch cards, 5-item bottom nav with elevated `+ New Order` FAB) and `MobileMoreHub` (Collections Queue, Notifications & WhatsApp Alerts Drawer, Communication Preferences, My Account, Help & Product Tours, Install App, Sign Out).
  - **Intake, Detail, Photos & Tracking**: Wired Cloudinary multi-photo upload (`work-order-attachments.tsx`), `Stage X of 7` progress strip, sticky bottom CTA bar, `All` + 12 status filters, `staffNamesById`, and Customer Tracking Link generate/rotate/copy/revoke controls.
  - **PWA & Guided Tours**: Generated provisional PNG icons (`icon-192.png`, `icon-512.png`, `maskable-512.png`, `apple-touch-icon.png`), updated `manifest.webmanifest`, created static-only `public/sw.js` (bypasses `/api/`, `/t/`, `/reset-password`) & `/offline`, and mounted `<ProductTourProvider>` with `SHOP_WEB_TOURS`.

### Mobile (`tevvit-mobile/`)
- Added `mustChangePassword` + `AuthRecoveryConfig`, created `SetNewPasswordPage` locked via `AppRouter` (`/set-new-password`), and added `"Forgot Password?"` modal sheet in `LoginPage`.
- Wired real Cloudinary photo upload (`presign` -> direct multipart via `Dio` -> `confirm`) & deletion in `OperationsRemoteDataSource`, `WorkOrdersBloc`, `WorkOrderIntakePage` (selected intake photos now upload after work order creation), and `WorkOrderDetailPage`.

---

## 2. Verification Results (All Executed on Final Code State)

| Check | Result | Notes |
| :--- | :---: | :--- |
| `cd tevvit-backend && go test -race -count=1 ./...` | **PASS** | All Go test packages passed with `-race` |
| `cd tevvit-backend && make test-integration` | **PASS (45/45, `33.630s`, `-race`)** | Live `postgres:17-alpine` (`127.0.0.1:5432/tevvit_dev`), including `TestPG01`–`16`, `TestPGOps01`–`17`, `TestPGHTTP01`, `TestPGPhaseB01`–`04`, `TestPGPhaseC01`–`05`, and 2 context tests |
| `cd tevvit-web && pnpm --filter @tevvit/ui test` | **PASS (14 files, 61 tests)** | Includes `ProductTour`, `PasswordInput`, `TevvitMoney`, `AppShell`, `MobileBottomNav` |
| `cd tevvit-web` `tsc --noEmit` (`shop-web`, `owner-admin`, `super-admin`) | **PASS (0 errors)** | Zero TypeScript errors across all 3 apps |
| `cd tevvit-web` `pnpm build` (`shop-web`, `owner-admin`, `super-admin`) | **PASS** | `shop-web` (`173 kB`), `owner-admin` (`154 kB`), `super-admin` (`163 kB`) |
| `cd tevvit-mobile && flutter analyze && flutter test` | **PASS (0 issues, 54/54)** | Includes `AppRouter.resolveRedirect` lock to `/set-new-password` and `WorkOrdersBloc` intake photo upload test |
| Live Browser E2E (`phase_c_qa.mjs` against `:3000`, `:3001`, `:3002`, `:8080`) | **PASS (27/27 checks, 13 screenshots)** | Verified `19A` login/reset/mandatory change across HQ -> Business -> Workspace, mobile login, auto-launched tour, intake + photo upload, tracking link, zero horizontal overflow across `360x780`, `390x844`, `412x924`, `430x932`, `768x1024`, `1280x800`, `More` hub, `manifest.webmanifest`, `/sw.js`, `/offline`, and `0` hydration errors |
| `cd tevvit-backend && make cleanup-qa-orgs` | **PASS** | Cleaned 7 disposable `b2-qa-*` QA organizations from `tevvit_dev`; `NidTech` (`tenant_8e5c45edee9d`) preserved |

*Honesty note on `consoleErrors=8` during `phase_c_qa.mjs`*: `1` intentional `401` when verifying rejection of an invalidated temporary password, `1`/`2` expected negative `400`/`403` during auth checks, and non-blocking `403` calls when `receptionist` opens Workspace (because `/organization/staff` requires `staff:read`).

---

## 3. Open External & Later-Phase Gates (Not Claimed Verified)

- **Cloudinary Live Credentials**: Presign/confirm/delete flow verified with mock/local adapter; real Cloudinary signed upload & authenticated delivery remain gated on credentials (**Phase F**).
- **Meta WhatsApp Live Delivery & Webhooks**: Outbox feed/retry verified locally; live Meta Cloud API sending/webhooks remain gated on credentials (**Phase F**).
- **Official Brand Assets & Physical Phone PWA Install**: Provisional geometric PNG icons are live for dev/QA; final SVG/PNG brand assets and physical iOS/Android Safari/Chrome A2HS testing remain open (**Phase F**).
- **Platform Admin Mandatory TOTP MFA (`SEC-T401-01`)**: Required before production launch (**Phase F**).

---

## 4. Next Recommended Step

Stop at **Founder Phase C Acceptance Checkpoint**. Once approved by the founder, proceed to **Phase D** (`T-506` Manual SaaS Subscription Billing per `ADR-0021` & `T-507` Owner Admin Business Analytics & Exports).
