# Tevvit Platform — Persistent Project Context

> This document is the durable memory of the Tevvit platform. Every new engineering session or AI agent must read this after `AGENTS.md` to understand the company, product, confirmed requirements, architecture, and open decisions without asking the founder to repeat prior context.

## 1. Company & Commercial Identity

- **Company**: Tevvit (`tevvit.com`)
- **Tagline**: *Make better happen.*
- **Admin Email**: `tevvit.official@gmail.com` | **Public Email**: `info.tevvit@gmail.com`
- **Product Category**: Service Operations Management Platform (multi-tenant SaaS).
- **Commercial Sub-Brand**: Not yet finalized. Do **not** hardcode an unapproved sub-brand name; use **Tevvit** as the platform identity.
- **Commercial Model**: Subscription SaaS owned by Tevvit. Customers subscribe to platform access; they do not own the source code. Every organization can have an **individually negotiated subscription agreement** (custom recurring price, setup fee, currency, interval, limits, entitlements).

## 2. First Confirmed Customer & Market Context

- **First Customer**: Electronics and home appliance repair business in the **UAE**.
- **Core Pain Points Replaced**: Manual sticker-based intake, forgotten follow-up calls, missing centralized repair records, poor status visibility, untracked customer approvals, payment/collection leakage, and lack of reporting.
- **Expansion Vision**: Industry-agnostic service operations (mobile repair, computer repair, auto workshops, maintenance companies, equipment servicing). Core schema uses generic service terminology (`work_orders`, `service_categories`, `quotations`, `handovers`) with validated `JSONB` custom fields.
- **Initial Localization**: UAE (`AED`, `Asia/Dubai`, `+971`), engineered from Day 1 for multi-country expansion (India `INR`/`Asia/Kolkata`/`+91`, Arabic/RTL, E.164 phones, UTC storage, currency-aware minor units).

## 3. Brand Identity & Design System

- **Brand Colours**: Electric Indigo `#4F46E5`, Periwinkle `#818CF8`, Midnight `#101828`, Off White `#F8FAFC`.
- **Logo Assets**: Confirmed official assets must be supplied by the founder into `assets/brand/`. Never recreate or approximate logos with synthetic SVG paths.
- **Typography (Stitch Design System)**:
  - Headings: `Wix Madefor Display`
  - Body / UI Labels: `Instrument Sans`
  - Reference IDs & Numerical Data: `Red Hat Mono`
- **Dynamic Tenant Branding**: Pre-auth and splash screens use industry-independent Tevvit branding. Post-auth apps dynamically apply the authenticated organization's logo, primary/secondary/accent colours (validated for WCAG contrast), and keep subtle *"Powered by Tevvit"* attribution. Super Admin always uses Tevvit branding.

## 4. Confirmed Technology Stack & Three-Repository Architecture (ADR-0017 & ADR-0018)

- **Repository Layout**: Three independent private Git repositories inside one shared local Antigravity workspace (`tevvit/`):
  - **`tevvit-backend/`**: Go modular monolith (`cmd/api`, `cmd/worker`, `cmd/migrate`), PostgreSQL 17, REST + OpenAPI v1 (`contracts/`), production EC2 deploy orchestration (`infrastructure/deploy/`), and canonical `docs/`.
  - **`tevvit-web/`**: Independent pnpm + Turborepo workspace with **three separate Next.js apps** (`apps/shop-web` :3000 `app.tevvit.com`, `apps/owner-admin` :3001 `owner.tevvit.com`, `apps/super-admin` :3002 `admin.tevvit.com`) and 7 shared packages (`ui`, `design-tokens`, `api-client`, `auth`, `validation`, `shared-types`, `config`).
  - **`tevvit-mobile/`**: Independent Flutter Android & iOS app (`flutter_bloc`, Clean Architecture, `responsive_sizer`, `dirham_symbol`, `dio`, `go_router`, `get_it`, `flutter_secure_storage`, Firebase Messaging & Crashlytics).
- **Infrastructure Direction**: Cost-conscious AWS EC2 hosting Nginx + 5 containers (`api`, `worker`, `shop-web`, `owner-admin`, `super-admin`) pulled from GHCR/AWS ECR (no source repos cloned on EC2), PostgreSQL (RDS vs. self-hosted pending cost approval), private S3, SSM Parameter Store, SES. Flutter distributes exclusively via Google Play & Apple App Store. No paid AWS resources provisioned without explicit founder approval.

## 5. Non-Negotiable Business & Architectural Invariants

1. **Tenant Isolation**: Schema-per-tenant (`tenant_<immutable_id>`) is the proposed default (see ADR-0007). Tenant schema names are immutable, internally generated, never derived from HTTP input or business names. All tenant queries pass through an authorized transaction-scoped tenant context.
2. **Backend Authority**: All authorization, tenant isolation, state transitions, subscription entitlements, and reference numbering are enforced server-side.
3. **Explicit State Machines**: Independent server-side state machines for Work Order, Quotation, Payment, WhatsApp Delivery, and Subscription. Never allow arbitrary status patches.
4. **Atomic Reference IDs**: Public references (e.g., `AME-000001`, `SFX-2026-000001`) are separate from immutable internal UUIDv7 primary keys, generated atomically inside DB transactions — never via `SELECT MAX(id) + 1`.
5. **WhatsApp Scope**: Strictly an **optional automated notification & structured approval channel** (Meta Cloud API). Never build a general chat inbox, free-text approval parser, or AI chatbot. Work orders must function 100% without WhatsApp.
6. **Financial Integrity**: Money is stored in integer minor units + ISO 4217 currency code (never floats). Never sum across currencies without explicit conversion. Customer service payments are strictly separated from Tevvit subscription payments.
7. **Backward Compatibility**: Mobile apps cannot be force-updated instantaneously. API v1 changes must remain backward-compatible; database migrations follow expand-and-contract.

## 6. Current Release Scope (Phase 1 — 10-Day Delivery Window)

- **Timeline**: December 10 – December 19, 2026 (Day 1 = Dec 10).
- **Primary Client Deliverable**: Responsive Shop Web / PWA + Owner Admin + Super Admin + Go Backend.
- **Parallel Deliverable**: Flutter Android & iOS operational app (store review timelines are separate from engineering completion).
- **Deferred from Phase 1**: Full workflow builder, automated recurring payment gateway billing, WhatsApp chat inbox, AI replies, full offline work order sync, inventory management, full accounting, advanced multi-branch operations, complex BI.

## 7. Open Decisions Requiring Founder Approval

| ID | Decision | Proposed Default | Reference |
| :--- | :--- | :--- | :--- |
| OD-01 | Final commercial product sub-brand & mobile bundle IDs (`com.tevvit.app` provisional) | Provisional `com.tevvit.app` | [`PROJECT_STATUS.md`](file:///Users/nadeerep/my_projects/tevvit/PROJECT_STATUS.md) |
| OD-02 | Schema-per-tenant ADR ratification | Schema-per-tenant (ADR-0007) | [`ADR-0007`](file:///Users/nadeerep/my_projects/tevvit/docs/decisions/ADR-0007-schema-per-tenant-strategy.md) |
| OD-03 | Expired subscription access policy | Read-only access + data export + renewal CTA | [`SUBSCRIPTIONS.md`](file:///Users/nadeerep/my_projects/tevvit/docs/product/SUBSCRIPTIONS.md) |
| OD-04 | Production AWS region & RDS vs self-hosted PostgreSQL | `me-central-1` (UAE) evaluation | [`ADR-0011`](file:///Users/nadeerep/my_projects/tevvit/docs/decisions/ADR-0011-aws-infrastructure-direction.md) |
| OD-05 | UAE PDPL data residency & retention policy | Documented checklist prior to launch | [`DATA_PRIVACY.md`](file:///Users/nadeerep/my_projects/tevvit/docs/security/DATA_PRIVACY.md) |
| OD-06 | Official Tevvit brand assets & Stitch HTML exports | Awaiting upload into `assets/brand/` & `references/stitch-designs/` | [`assets/brand/README.md`](file:///Users/nadeerep/my_projects/tevvit/assets/brand/README.md) |
