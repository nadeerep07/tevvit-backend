# Tevvit Platform — Authoritative Screen Inventory

> **Scope**: Maps every planned and implemented screen across **Tevvit Workspace** (`apps/shop-web`), **Tevvit Business** (`apps/owner-admin`), **Tevvit HQ** (`apps/super-admin`), **Tevvit Track** (`track.tevvit.com`), and **Flutter Workspace** (`tevvit-mobile/`) to its Stitch reference and target delivery phase.

## 1. Tevvit Workspace (`apps/shop-web`, `:3000`, `app.tevvit.com`)

| Screen ID | Screen Name | Stitch Reference | Target Breakpoints | Current State (Phase C) | Target Phase |
| :--- | :--- | :--- | :--- | :--- | :---: |
| `WS-01` | Staff Sign In & Account Recovery | `tevvit_mobile_login*`, `tevvit_desktop_login*` | Mobile, Tablet, Desktop | **Implemented & Verified**: Mobile Stitch SVG hero + `Welcome back`, `PasswordInput`, `Forgot password?`, `/reset-password`, mandatory `SetNewPasswordCard` | **C (Awaiting Founder Close)** |
| `WS-02` | Mobile & Desktop Operational Dashboard | `tevvit_operational_dashboard_mobile`, `_desktop` | Separate Mobile (`360–767`) vs Tablet/Desktop (`>=768/1024`) | **Implemented & Verified**: `MobileHomeDashboard` (curved branded header, org date/greeting, 2×2 KPIs, failed-WA retry banner, recent Stitch cards, 5-tab FAB bottom nav) + desktop shell preserved | **C (Awaiting Founder Close)** |
| `WS-03` | Work Orders List & Search | `tevvit_work_orders_desktop`, `_dashboard_mobile` | Mobile, Tablet, Desktop | **Implemented & Verified**: Search, `All` + all 12 lifecycle status filters, `staffNamesById`, Stitch cards | **C (Awaiting Founder Close)** |
| `WS-04` | Fast Work Order Intake (with Inline Customer & Photos) | `tevvit_create_work_order_mobile`, `_desktop` | Full-screen mobile / workspace modal | **Implemented & Verified**: `SearchableCustomerPicker`, inline `+ Register`, camera/gallery upload (`presign`/`confirm`), technician & WhatsApp controls | **C (Awaiting Founder Close)** |
| `WS-05` | Work Order Detail (Inspection, Quote, Approval, Repair, Payment, Handover, Photos & Tracking) | `tevvit_work_order_details_mobile`, `_desktop`, `tevvit_inspection_quotation_desktop` | Full-screen mobile w/ sticky bottom CTA / desktop 2-col | **Implemented & Verified**: Stage X of 7 progress strip, Cloudinary photos (`presign`/`confirm`/`delete`), Customer Tracking Link generate/rotate/copy/revoke, sticky CTA bar | **C (Awaiting Founder Close)** |
| `WS-06` | Collections Queue (`READY_FOR_COLLECTION` & Balance Due) | `tevvit_work_orders_desktop` / `tevvit_operational_dashboard_desktop` | Mobile, Tablet, Desktop | **Implemented & Verified**: Accessible via Desktop nav `Collections & Hub` and Mobile `More` hub (`Collections & Ready for Pickup`) | **C (Awaiting Founder Close)** |
| `WS-07` | Customers Directory, Detail, Create & Edit | `tevvit_operational_dashboard_mobile` | Mobile, Tablet, Desktop | Implemented & verified (`PATCH /customers/{id}` verified) | **B.2 (Done)** |
| `WS-08` | Customer Responses & Notifications | `tevvit_customer_responses_desktop`, `tevvit_operational_dashboard_mobile` | Bell drawer + dedicated list | **Implemented & Verified**: `NotificationsDrawer` + `/organization/notifications` (`FAILED`/`DEAD_LETTER` filtering + idempotent retry) | **C (Awaiting Founder Close)** |
| `WS-09` | More Menu (Mobile Hub) | `tevvit_operational_dashboard_mobile` | Mobile `< 1024px` | **Implemented & Verified**: `MobileMoreHub` (Collections, Inspections/Quotes, Notifications, Comm Preferences, My Account, Help & Tours, Install App, Sign Out) | **C (Awaiting Founder Close)** |
| `WS-10` | Communication Preferences | `tevvit_whatsapp_default_settings_mobile` | Mobile, Desktop | **Implemented & Verified**: Accessible via `More` hub & Workspace shell | **C (Awaiting Founder Close)** |
| `WS-11` | Profile, Account & Self-Service Password | `tevvit_operational_dashboard_mobile` | Mobile, Desktop | **Implemented & Verified**: `AccountSecurityView` + `SetNewPasswordCard` across HQ, Business & Workspace | **C (Awaiting Founder Close)** |
| `WS-12` | Help & Guides (Replayable Product Tours + Install Guide) | `PRODUCT_TOUR_ARCHITECTURE.md` | Mobile, Desktop | **Implemented & Verified**: `SHOP_WEB_TOURS` + `<ProductTourProvider>` + replayable Help & Install guides in `More` | **C (Awaiting Founder Close)** |
| `WS-13` | Offline Fallback & PWA Install Guide | `PWA_ARCHITECTURE.md` | Mobile PWA | **Implemented & Verified**: `manifest.webmanifest` (provisional 192/512/maskable/apple icons), `/sw.js` (never caches `/api/` or `/t/`), `/offline`, `usePwaInstall` | **C (Awaiting Founder Close)** |

## 2. Tevvit Business (`apps/owner-admin`, `:3001`, `owner.tevvit.com`)

| Screen ID | Screen Name | Stitch Reference | Current State | Target Phase |
| :--- | :--- | :--- | :--- | :---: |
| `BZ-01` | Business Admin Sign In | `tevvit_desktop_login` | Implemented & verified (`role_key` fixed) | **B.2 (Done)** |
| `BZ-02` | Business Overview (Desktop & Mobile) | `owner_admin_business_overview_desktop`, `_mobile` | Basic 4 KPIs + recent 5 orders (needs charts, queues, date filter, mobile layout) | **D1** |
| `BZ-03` | Work Orders, Customers, Tech Workload & Collections Oversight | `owner_admin_team_management_desktop` | Work Orders read view only | **D1** |
| `BZ-04` | Staff & Roles Management | `owner_admin_team_management_desktop` | Implemented & verified (`/organization/staff` 200 OK) | **B.2 (Done)** |
| `BZ-05` | Finance: Payments, Balances & Revenue Reports / CSV Export | `owner_admin_business_overview_desktop` | **Not implemented** | **D1** |
| `BZ-06` | Service Categories | `tevvit_multi_tenant_branding` | Implemented | **B (Done)** |
| `BZ-07` | Business Profile, Dynamic Branding & Cloudinary Logo Upload | `tevvit_multi_tenant_branding` | Hex colors + URL only (Cloudinary upload + mobile preview in D1) | **D1** |
| `BZ-08` | WhatsApp & Tracking Defaults | `tevvit_whatsapp_automation_desktop` | **Not implemented** | **D1** |
| `BZ-09` | Subscription & Manual SaaS Billing (`ADR-0021`) | `owner_admin_my_subscription_desktop` | Read-only limits inside Branding tab only | **D2** |
| `BZ-10` | Help, Tours & Support | `PRODUCT_TOUR_ARCHITECTURE.md` | **Not implemented** | **D1 / E** |

## 3. Tevvit HQ (`apps/super-admin`, `:3002`, `admin.tevvit.com`)

| Screen ID | Screen Name | Stitch Reference | Current State | Target Phase |
| :--- | :--- | :--- | :--- | :---: |
| `HQ-01` | Platform Admin Sign In (+ Mandatory TOTP MFA in Phase F) | `super_admin_secure_login_desktop` | Implemented (MFA in Phase F blocker) | **B.2 / F** |
| `HQ-02` | Platform Dashboard & Multi-Currency Analytics | `super_admin_platform_overview_desktop` | **Not implemented** | **E** |
| `HQ-03` | Organizations List & Onboarding Drawer | `super_admin_organizations_desktop`, `_onboard_*` | Implemented & verified | **B.2 (Done)** |
| `HQ-04` | Organization Detail Workspace (5 Tabs + Lifecycle) | `super_admin_organizations_desktop` | Implemented & verified | **B.2 (Done)** |
| `HQ-05` | Subscriptions Agreements | `super_admin_organizations_desktop` | Implemented | **B -> D2** |
| `HQ-06` | SaaS Billing, Legal Issuer, Payment Methods & Payment Verification (`ADR-0021`) | `SAAS_BILLING_AND_PAYMENT_COLLECTION.md` | **Not implemented** | **D2** |
| `HQ-07` | Product Management (Modules, Feature Flags, Quotas, App Versions, Announcements) | `super_admin_platform_overview_desktop` | **Not implemented** | **E** |
| `HQ-08` | Platform Operations (WhatsApp, Cloudinary, Background Jobs, Support Mode, System Health) | `super_admin_platform_overview_desktop` | **Not implemented** | **E** |
| `HQ-09` | Administration (Platform Admins, Security Sessions, Global Audit Logs) | `super_admin_platform_overview_desktop` | Org-level Audit Log only | **E** |

## 4. Tevvit Track (`track.tevvit.com` / `/t/[token]`) & Native Flutter Workspace (`tevvit-mobile`)

- `TR-01` (`/t/[token]`): Public Order Status, Quotation Breakdown, `POST` Approval/Decline & Payment Summary — Implemented (`T-308`/`309`); live end-to-end QA + staff link share UX completes in **Phase C**.
- `FL-01..07` (`tevvit-mobile`): Auth, Dynamic Theme, Splash, Operational Dashboard, Customers, Work Order Intake/Detail — `52/52` unit tests pass; Cloudinary `_selectedPhotos` upload wiring completes in **Phase C**, App Store/Play release + physical QA in **Phase F**.
