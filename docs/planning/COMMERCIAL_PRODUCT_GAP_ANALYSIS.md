# Commercial Product Gap Analysis and HQ-First Roadmap

**Review date:** 2026-12-14  
**Scope:** Tevvit HQ (Super Admin), Tevvit Business (Owner Admin), Tevvit Workspace (Shop Web and Flutter), backend, OpenAPI, platform/tenant database schemas, ADRs, roadmap and task breakdown.  
**Disposition:** The tables below preserve the baseline gaps found before T-506. The implementation delta is recorded separately below; existing T-506 acceptance criteria are not rewritten.

## 1. Executive summary

Tevvit has a strong operational product foundation: tenant onboarding and lifecycle, core repair workflows, owner/staff authentication and staff CRUD, per-organization subscription agreements, feature/limit enforcement, operational payments, and durable notification jobs are implemented. The principal commercial gap is the **platform operations control plane**: HQ can onboard and manage organizations and create subscription agreements, but cannot operate the SaaS billing ledger, inspect cross-platform commercial metrics, manage its administrator roster, or monitor integrations/jobs through purpose-built HQ workflows.

The requested order is feasible with one dependency constraint: **T-506 (Phase D manual SaaS billing) is the prerequisite for trustworthy collected/invoiced revenue reporting.** Dashboard definitions and aggregation contracts can be prepared first, but MRR/ARR and cash collection must not be presented as authoritative until the agreement and invoice/payment records needed to calculate them exist. Revenue must always be grouped by ISO currency; do not make a synthetic single-currency total.

The current plan already allocates foundational billing to **T-506 / Phase D**, owner business completion to **T-507 / Phase D**, and extended HQ operations to **T-508 / Phase E**. Production hardening and external integration verification are **T-509/T-510 / Phase F**. This analysis does not rewrite those task acceptance criteria. Additional admin roster/global audit/support/settings coverage is proposed as follow-on work after the existing T-508 scope is preserved.

T-402 founder acceptance remains open. Founder separately authorized T-506 implementation to proceed without marking T-402 complete. T-214 WhatsApp remains on hold and does not block T-506. The separate authentication security session owns authentication/security code changes.

### T-506 implementation delta (2026-12-14)

T-506 is **IN_PROGRESS**, not complete. The implementation now includes platform migration `00007`, manual/setup/recurring invoice services, confirmed external payments and allocations, payment submissions, credits, currency-separated totals, invoice PDFs, audited issuer/payment-instruction actions, mounted billing routes, OpenAPI v1.4.0 and HQ/Owner billing screens. The changed baseline rows are marked **Partially implemented** in `PRODUCT_FEATURE_COVERAGE_MATRIX.md`. Browser workflows, remaining receipt/history detail, complete scope verification and founder acceptance remain separate. Migration `00006` is reserved for Session 2; no migration has been applied to `tevvit_dev`.

## 2. Classification definitions and evidence limits

- **Fully implemented:** the intended usable capability is present across the needed persistent backend, authorization, contract and UI layers. External production acceptance can still be separately gated.
- **Partially implemented:** a material part works, but important commercial workflows, filters, operational controls or verification are absent.
- **UI only:** user interface exists without a functioning server-side capability. No requested core feature below is classified this way; a visible button or view does not establish implementation.
- **Backend only:** persistent/service capability exists, but no usable HQ/Business UI exposes it.
- **Missing:** no meaningful end-to-end implementation exists. A spec, type, contract path, or stub alone does not count.
- **Deferred:** explicitly placed in a future roadmap phase or excluded from current scope.

Evidence was checked against `WORK_BREAKDOWN.md`, `PRODUCT_FEATURE_COVERAGE_MATRIX.md`, OpenAPI v1.3.0 at baseline, mounted routes in `internal/platform/httpserver/server.go`, Go modules and PostgreSQL migrations, plus the actual Web/Flutter feature trees. The coverage matrix is useful but has stale claims that this review corrects below: `platform.mobile_app_versions` already exists in migration 00001; `platform.subscription_agreements` and `platform.audit_logs` also exist. Their existence does not imply management UI/API coverage. Phase C verification figures in the coverage matrix are historical; this report does not claim to rerun tests.

## 3. Tevvit HQ capability gap matrix

| HQ capability | Classification | Existing implementation and gap |
|---|---|---|
| Platform dashboard and SaaS metrics | **Missing** | HQ currently opens to Organizations; four organization-list counters are not an operational dashboard. No platform KPI or metric aggregation endpoint/contract/UI exists. |
| Organization lifecycle management | **Fully implemented** | Onboarding, detail workspace, edit, suspend/reactivate, retry provisioning and owner password reset are mounted platform endpoints backed by platform organization/provisioning/audit data and HQ screens. This is the current HQ strength. |
| Subscription agreements and entitlement enforcement | **Partially implemented** | Versioned custom agreements, price/currency/interval, entitlements, limits, and active entitlement resolution/enforcement exist. HQ can create/list agreements. No first-class global plan catalog/registry, robust agreement amendments/retirement management, current usage reporting, or complete billing lifecycle exists. JSON feature flags are not themselves a global module registry. |
| Subscription billing, invoices, payment records | **Missing** | T-506 is a spec and accepted ADR, not an implementation. No Phase D invoice/payment tables or mounted billing handlers. The OpenAPI and API client carry legacy `billing-records` shapes, but those are not mounted behavior and are not the ADR-0021 invoice/submission/confirmed-ledger model. |
| Revenue analytics: MRR, ARR, churn | **Missing** | Agreement prices provide a future input, but there is no platform aggregation, defined churn cohort/period semantics, invoice ledger, revenue endpoint, or HQ screen. MRR/ARR must be currency-separated; cash collected must come only from confirmed ledger entries. |
| Platform administrator management and permissions | **Implemented (2026-12-18)** | HQ roster with invite (one-time password, forced change, forced MFA), deactivate with reason (self and last-admin refused, row-locked against races, sessions revoked), reactivate and MFA reset; all actions audited. Single `super_admin` role; finer roles not yet needed. |
| Audit logs | **Implemented (2026-12-18)** | `GET /api/v1/platform/audit-logs` across all organizations with event, actor email, organization, resource, result and date filters plus keyset pagination; HQ Audit Log screen with detail view (before/after, reason, request ID). Failed MFA attempts are recorded as FAILURE. |
| Organization integration health | **Backend only** | Tenant-scoped notification outbox, delivery state, retry endpoint, WhatsApp processor and media adapter exist. No cross-organization health/credentials/configuration view in HQ; no platform aggregation endpoint. Meta live stages remain on hold per T-214. |
| System health and background job monitoring | **Backend only** | `/healthz`, `/readyz`, worker/outbox machinery and per-tenant delivery state exist. No HQ health dashboard, fleet job status/dead-letter queue view, global retry workflow, or operational alert history. A readiness probe is not a monitoring console. |
| Client support | **Missing** | Support-ticket backend/data model and Business/HQ ticket workflow are absent. Audited support mode is named in T-508 but full support workflow and data-access boundaries need explicit acceptance criteria. |
| Platform settings | **Partially implemented** | Basic `/api/v1/app-config` exists but serves hardcoded values; the mobile app versions table exists but no HQ management routes/screens connect to it. Legal issuer/payment instructions are specifically Phase D/T-506. No general platform settings or announcement management UI. |
| App version administration and announcements | **Backend only** | `mobile_app_versions` table exists; app-config endpoint is hardcoded and Flutter has a version evaluator/client side. Contract/client advertise `/platform/app-versions`, but the Go router does not mount those operations. Announcement tables/endpoints/UI are absent. |
| Platform authentication and account self-service | **Fully implemented** | Separate `platform_admin` audience, session/cookie isolation, DB-backed eligibility and password/account security workflows exist. Production TOTP MFA is implemented and required in staging/production (SEC-T401-01, 2026-12-18). |

### Contract and schema reconciliation

- **Mounted and usable today:** `/platform/organizations*`, `/platform/organizations/{id}/subscriptions`, `/organization/entitlements`, organization staff/notifications, health/readiness, and `/app-config`.
- **Advertised but not mounted:** platform `/billing-records` and `/app-versions`; the shared TypeScript client has methods/types. Route-contract synchronization currently treats some of these as expected paths; this should be reconciled explicitly when those product tasks begin, rather than treating an advertised path as a working endpoint.
- **Present schema without requested control-plane workflow:** `subscription_agreements`, `platform_admins`, `audit_logs`, `tenant_provisioning_runs`, `mobile_app_versions`.
- **Not present for Phase D:** ADR-0021 issuer/payment instructions, SaaS invoices, owner payment submissions, confirmed payments/allocations, receipts and credit notes. Their absence is expected until T-506.

## 4. Tevvit Business and Tevvit Workspace gaps

| Capability | Classification | Existing implementation and gap |
|---|---|---|
| Business overview | **Partially implemented** | Live work-order/staff reads and basic counts/amounts exist. Current collection/outstanding summaries are computed from a bounded client-side work-order list and agreed amounts; they are not a date-filtered financial ledger/report and should not be presented as accounting totals. Actionable queues and period selection remain open. |
| Staff and technician management | **Fully implemented** | Owner/manager staff list, create/update, role assignment, activation/deactivation, seat checks, session revocation and password reset are backed by platform APIs. Technician assignments/workload analytics and richer access-permission administration are not included. |
| Operational reports and repair analytics | **Partially implemented** | Work-order monitoring and core operational reads exist; no report/aggregation API, date filters, repair turnaround/failure/rework analytics, technician workload/SLA views, or export pipeline. |
| Business financial reports and CSV export | **Missing** | Shop payments are recorded in the tenant operational ledger, but owner reporting/aggregation and export endpoint/UI are absent (T-507). Keep these reports distinct from Tevvit SaaS billing. |
| Business configuration | **Partially implemented** | Service categories, organization profile and branding/theme configuration exist. Logo upload and WhatsApp preferences are incomplete; branding does not permit editing negotiated plan/price/entitlements. Currency/locale values need consistent validated settings behavior. |
| Owner subscription visibility | **Partially implemented** | Read-only entitlements/plan information is available. Invoice/receipt history, payment instructions and Report Payment await T-506. No nonfunctional “Pay Now” control should be introduced. |
| Owner help, guided support | **Missing** | Product tour provider exists, but Owner Admin tour registry is empty and support ticket submission/backend workflow is absent. |
| Workforce web operations | **Fully implemented** | Tevvit Workspace supports mobile-first operational dashboard, intake, customers, work orders, inspections, quotations, operational customer payment recording, handover/closure, notifications, tracking links and media workflows. This is operational workflow coverage, not owner reports or workforce analytics. |
| Flutter workforce operational workflows | **Partially implemented** | Auth/recovery, work-order list/intake/detail, inspections/quotes/payments/handover and photo client wiring exist; current documented engineering verification is 54/54 unit tests and clean analysis. Owner reporting, admin capabilities, and physical device/store acceptance remain outside current completed scope. |
| Workforce guides and role-specific tours | **Partially implemented** | Shop Web tour registry/help exists. Owner and Super Admin registries are empty; role-specific Flutter tours are not complete (T-507). |
| Online subscription checkout, automated recurring collection | **Deferred** | Future Phase 3 roadmap; current accepted decision is manual external billing. |
| Advanced BI, forecasting, SLA benchmarking | **Deferred** | Future Phase 4 roadmap; basic commercial and operational reporting should not be confused with advanced BI. |
| Full inventory/accounting, complex multi-branch operations, workflow builder | **Deferred** | Explicitly excluded from Phase 1 / future scope. |

## 5. Dependency-aware implementation roadmap

The P0/P1/P2 labels below are proposed sequencing for the founder's new HQ-first direction. Existing task IDs, phase assignments and acceptance criteria remain as written. A proposed task is not an implicit change to a currently accepted task.

### P0 — Close gates and establish commercial records

1. **T-402 founder acceptance (existing, Phase C):** keep acceptance open and do not mark it complete. Founder has explicitly authorized T-506 to proceed while T-402 remains open; this authorization does not change T-402 criteria.
2. **T-214 WhatsApp (existing independent hold):** retain ON HOLD / deferred, including its independent acceptance criteria and unresolved commercial restrictions. Founder direction removes T-214 as a dependency or blocker for T-506 and unrelated Phase D commercial work; no live sends or acceptance waivers are implied.
3. **T-506 — Phase D, P0, unchanged:** implement ADR-0021 manual SaaS billing first. It unlocks actual invoice/payment state, owner billing, and later collected-revenue analytics. Preserve manual collection, configurable truthful issuer details, integer minor units, explicit currency, atomic verification, audit trail, and no gateway requirement. Migration `00006` is reserved for Session 2; T-506 uses `00007` onward after checking availability. Apply migrations only to an isolated test database until separately authorized.
4. **Add proposed HQ admin/audit follow-on (new, P0 before broad platform operations):** add platform administrator roster/role lifecycle, last-active-admin protection, central authorization policy, and global audit search. Reuse existing tables and audit writer where possible. Do not add an alternate authorization source or bypass existing platform permission middleware. This is additional work, not currently in T-508 acceptance.

### P1 — Operate Tevvit HQ, then complete Business

5. **T-508 — Phase E, P1, unchanged:** retain its stated extended HQ control-centre criteria: multi-currency dashboard, modules/flags, DB-backed app versions, announcements, integration/outbox monitoring and audited support mode. Its dependency on T-506 and T-507 remains unchanged. Sequence dashboard inputs only after billing ledger semantics are implemented; show per-currency measures and label invoiced, confirmed collected, and agreement run-rate separately.
6. **Proposed HQ support/settings completion (new, P1):** define and implement support ticket lifecycle, non-impersonating tenant support context, audited read-only support mode boundaries, and management UI for platform settings. Reconcile `app-config` with existing app-version persistence before allowing settings edits. Include integration health summary and worker/job visibility as real persisted measurements.
7. **T-507 — Phase D, P1, unchanged:** complete Tevvit Business dashboard, financial reports/CSV, logo upload, role-specific tours. The current task depends on T-506; preserve its scope. If founder wants HQ-before-Business code sequencing, keep T-507 acceptance untouched but schedule its implementation after T-506 foundational billing and alongside/after the HQ core; reconcile T-508's existing formal dependency on T-507 before taking T-508 to acceptance.
8. **Proposed Owner Admin operations/reporting follow-on (new, P1):** actionable queues, date-range operational reports, technician workload/repair analytics and complete business configuration. Use server-side authorized aggregation and CSV generated from the same definitions; avoid bounded client-side list totals.

### P2 — Workforce depth and deferred capabilities

9. **Proposed Workforce analytics (new, P2):** technician-focused performance/workload and repair metrics surfaced in Tevvit Workspace/Flutter only after backend definitions, privacy and access controls exist. Keep the existing core workflow stable and mobile API v1 backward-compatible.
10. **Retain explicit deferrals:** online recurring gateway billing and self-serve signup (Phase 3); advanced BI/forecasting, branch-level SLA benchmarking, selective offline-first sync and time-bound audited impersonation (Phase 4 or separately approved scope); full inventory/accounting/workflow-builder features remain deferred.

### Existing phase/task mapping (acceptance criteria preserved)

| Existing task | Phase / priority | Relevant capabilities | Status/constraint |
|---|---|---|---|
| T-501, T-502 | B / P0 | Organization lifecycle foundations, staff CRUD, HQ organization workspace | Verified engineering; awaiting founder close as recorded. |
| T-503–T-505 | C / P0 | Workforce core, tours, media/tracking/auth parity | Engineering verified; founder acceptance remains open under T-402. |
| T-506 | D / P0 | Manual SaaS invoices, external payment instructions/reports, atomic verification, FX reconciliation, receipts/credit notes | **IN_PROGRESS**; migration 00007 and core API/UI/ledger implementation verified only on an isolated PostgreSQL database. Browser/business acceptance and receipt/instruction UX follow-ups remain. |
| T-507 | D / P1 | Business dashboard, financial exports, logo upload, role-specific tours | Planned; next after accepted T-506; preserve specified acceptance scope. |
| T-508 | E / P1 | HQ dashboard, module registry/flags, DB app versions, announcements, integration/outbox monitoring, audited support mode | Planned after T-507; preserve specified acceptance scope. Does not fully cover admin roster/global audit/support tickets/general platform settings. |
| T-509 | F / P0 | TOTP MFA, distributed limiter, backup/restore drill, executable restart verification | Planned production hardening. Do not overlap the separate auth security session's code changes. |
| T-510 | F / P0 | Live Meta/Cloudinary, brand sign-off, physical mobile PWA verification | External gates; T-214 remains on hold and credentials/approvals are not implied. |

## 6. Architecture and integrity constraints for implementation

- Continue platform control-plane operations in `platform.*`; keep tenant operational records in each authorized tenant schema with transaction-local tenant context. No broad tenant PII viewer is implied by HQ analytics/support.
- Reuse centralized backend authorization, platform-admin verification, session revocation and audit logging. Do not let HQ visibility become tenant data access by default.
- Preserve ADR-0013 custom per-organization versioned agreements; a plan catalog is optional product administration and must not replace negotiated agreement snapshots.
- Preserve ADR-0021 manual external billing and separate SaaS collection from shop/customer payments. Store integer minor units and ISO 4217 currency codes; never float or sum across currencies without explicit conversion and recorded source/rate.
- Define MRR/ARR as normalized contract run-rate by currency, with explicit inclusion rules for trial, grace, suspended, expired, custom interval and setup fee. Define churn period/cohort before dashboards; do not infer cash revenue from contract values.
- Build reporting from backend aggregates with bounded date ranges, pagination where appropriate, authorization and CSV parity. Do not infer totals from capped frontend list calls.
- Treat route/contract/client alignment as a release requirement: contract paths without mounted backend behavior are not implemented. Keep `/api/v1` backward-compatible for installed Flutter clients and use expand-and-contract migrations.
- Do not activate production-like fake values, seeded financial metrics, decorative/nonfunctional controls, or fake payment success. Empty/unknown data should be explicit and honest.

## 7. Risks and open sequencing decisions

1. **T-214 dependency:** founder direction resolves the commercial schedule: T-214 remains independently deferred and has no dependency edge to T-506 or T-507. Its acceptance criteria and commercial restrictions remain intact.
2. **T-508 dependency vs HQ-first priority:** T-508 formally depends on T-507. An HQ-first delivery can start nondependent discovery/design and admin/audit tasks, but accepting T-508 as a whole before T-507 would violate its listed dependency. Keep acceptance criteria and dependency intact unless formally revised.
3. **Revenue data maturity:** meaningful collected revenue requires T-506. MRR/ARR require explicit agreement normalization rules; churn needs a defined observation period and status transition semantics.
4. **Feature registry semantics:** current agreement flags are per-agreement values; they do not define a catalog, compatibility/versioning policy or global kill switch. T-508 should establish those semantics before exposing toggles.
5. **App version drift:** the version table exists but public config is hardcoded and admin routes are unmounted. Reconcile response compatibility with Flutter clients before replacing the public source of truth.
6. **Security overlap:** TOTP/admin management touches privileged auth. Coordinate with the separate authentication security session before assigning or editing those code paths; this document does not assign ownership or modify code.

## 8. Source references

- [Work breakdown and current Phase D–F task criteria](WORK_BREAKDOWN.md)
- [Product feature coverage matrix](PRODUCT_FEATURE_COVERAGE_MATRIX.md)
- [ADR-0013 custom subscription agreements](../decisions/ADR-0013-custom-subscription-agreements.md)
- [ADR-0015 manual Phase 1 billing](../decisions/ADR-0015-manual-phase-1-billing.md)
- [ADR-0021 manual SaaS billing and external payment verification](../decisions/ADR-0021-manual-saas-billing-and-external-payment-verification.md)
- [ADR-0007 schema-per-tenant strategy](../decisions/ADR-0007-schema-per-tenant-strategy.md)
- [ADR-0010 authentication/session strategy](../decisions/ADR-0010-authentication-session-strategy.md)
- [ADR-0016 shared OpenAPI v1 contract](../decisions/ADR-0016-shared-openapi-contracts.md)
- [SaaS billing and payment collection specification](../architecture/SAAS_BILLING_AND_PAYMENT_COLLECTION.md)
- [Current T-402 founder acceptance handoff](../handoffs/2026-12-14-T402-founder-acceptance-environment-prep.md)


## Status update — 2026-12-18 (T-508 HQ operations, customer messages, mobile)

Implemented and verified (Go unit + PostgreSQL integration suites, web typecheck/tests, headless-browser checks on desktop and iPhone viewports):

- **Customer WhatsApp messages.** Per-event setting in Business (Automatic / Ask me first / Off, optional extra sentence, live preview). "Ask me first" messages wait in Workspace (home list and work-order drawer) for Send or Don't send; text is editable. Until Meta credentials are configured, Send opens WhatsApp on the device (`wa.me`, prefilled). Customers with WhatsApp off never get messages; the per-order choice made while booking (`whatsapp_mode` AUTO / MANUAL / DISABLED) now applies. Business-initiated messages outside the 24-hour window still need Meta-approved templates.
- **Faster booking on phones.** Four numbered steps, tap-to-pick categories, one-tap common problems, brand/model/serial folded away, booking button that names what is missing; 16px fields stop iPhone zoom; drawer respects the iPhone home bar.
- **Install to home screen.** Workspace and Business show an install card (one tap on Android/desktop Chrome, Share → Add to Home Screen guide on iPhone/iPad). Business is now a PWA (manifest, icons, minimal service worker that never caches pages or API responses).
- **Shared shell on phones.** Apps with more than five sections get a "More" sheet so no page is unreachable; the header stacks instead of squeezing the title.
- **HQ Overview** (`GET /api/v1/platform/overview`): shop counts, monthly recurring value and outstanding/overdue per currency (never mixed), payment reports waiting, plans ending in 14 days, shops needing attention, busiest shops, newest shops.
- **HQ Billing redesign**: one invoice list across all shops (`GET /api/v1/platform/invoices`, filters: unpaid, overdue, paid, shop, search); per-invoice panel for PDF, confirmed payment and credit note; payment-report queue with shop names; new-invoice drawer with shop picker (no IDs to paste); issuer profile and payment methods under Settings.
- **HQ Announcements** (`platform.announcements`, migration 00010): banner to all shops or one shop, Information / Warning / Urgent, optional start and end, take down anytime; publish and end are audited. Shops read `GET /api/v1/announcements` (also while suspended); urgent banners cannot be dismissed.
- **HQ System Health** (`GET /api/v1/platform/system-health`): database status and latency, platform and shop schema versions, customer-message status counts for the last 7 days across shops, stuck and failed messages with errors, failed shop setups, release tag (`TEVVIT_RELEASE`) and configured providers (no secrets).

Still open from T-508: module registry / feature flags, DB-backed mobile app versions, audited support mode.
