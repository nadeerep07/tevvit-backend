# Phase 1 Delivery Roadmap (10-Day Client Commitment)

> **Baseline Window**: **December 10 – December 19, 2026** (Day 1 = December 10, 2026).
> **Primary Client Deliverable**: Responsive Shop Web / PWA + Owner Admin + Super Admin + Go Backend.
> **Parallel Deliverable**: Flutter Android & iOS operational app (App Store / Google Play review timelines are tracked separately from engineering completion).

## Daily Execution Plan

| Day | Date | Critical Path Objectives | Parallel Workstreams | Milestone |
| :---: | :--- | :--- | :--- | :--- |
| **Day 1** | Dec 10 | Wave 0 & Wave 1: Monorepo, docs, 16 ADRs, OpenAPI v1 baseline, Go/Next.js/Flutter/Docker/CI scaffolding, Antigravity multi-agent setup | Upload official Tevvit brand assets & Stitch exports | **M1: Foundation Ready** |
| **Day 2** | Dec 11 | Wave 2: Tenant schema provisioner (`T-201`), Argon2id + JWT + rotating sessions + RBAC (`T-202`), full OpenAPI v1 schemas (`T-204`) | Stitch UI primitives (`T-205`), Flutter auth + theme + version check (`T-206`) | **M2: Auth & Tenancy Live** |
| **Day 3** | Dec 12 | Organization onboarding, dynamic branding API, entitlements, atomic reference ID generator (`T-203`) | Shop Web auth/shell + Super Admin onboarding UI against mocks | **M3: Tenant Onboarding Live** |
| **Day 4** | Dec 13 | Customers, service categories, Work Order registration & explicit state machine (`T-301`) | Shop Web intake & work order list; Flutter work order list & intake | **M4: Intake & State Machine** |
| **Day 5** | Dec 14 | Inspections, versioned quotations, manual approvals, payments (idempotent), handover (`T-302`) | Shop Web inspection/quote/payment UI; Flutter detail & transition screens | **M5: Core Lifecycle Complete** |
| **Day 6** | Dec 15 | Private S3 presigned uploads + WhatsApp Cloud API worker + signed quick-reply webhooks (`T-303`) | Owner Admin routes (`T-305`: staff, roles, branding, WhatsApp settings, dashboard) | **M6: Integrations & Owner Admin** |
| **Day 7** | Dec 16 | Wire Shop Web, Owner Admin, Super Admin (`T-306`), and Flutter (`T-307`) to live Go API (replace all mocks) | Super Admin custom subscriptions & manual billing flows | **M7: End-to-End Integration** |
| **Day 8** | Dec 17 | Security & tenant isolation test suite (`T-401`): cross-tenant denial, pool leakage, 50x concurrency, webhook replay | Playwright responsive tests (`390px`–`1440px`), PWA install & offline states, Flutter widget/BLoC tests | **M8: Security & QA Verification** |
| **Day 9** | Dec 18 | Bug fixes, staging deployment (pending AWS approval), backup/restore drill (`T-403`), UAE client org onboarding rehearsal | Final Flutter release candidate build verification | **M9: Staging Sign-Off** |
| **Day 10** | Dec 19 | Production launch readiness (with founder approval), first UAE client tenant provisioned & verified, handover | Ongoing mobile store submission prep once bundle IDs finalized | **M10: Phase 1 Client Delivery** |

## External Blockers to Monitor Immediately
1. Official Tevvit logo assets (`assets/brand/`) and Stitch HTML exports (`references/stitch-designs/`).
2. Founder approval of AWS region (`me-central-1`), RDS vs. self-hosted Postgres, and live DNS cutover.
3. Client's Meta WhatsApp Business Platform credentials & approved template names (note: launch is **not** blocked by Meta approval because the entire workflow functions with WhatsApp disabled).
4. Final commercial sub-brand and Android/iOS bundle identifiers before store submission.

## Minimum Acceptable Client Delivery (Day 10)
A production-secure, responsive Shop Web PWA + Owner Admin + Super Admin + Go Backend where the UAE client can register customers and work orders with custom IDs, inspect items, issue versioned quotations, record approvals (WhatsApp or phone/in-person), track repairs, record partial/full payments, confirm handovers, and view operational/revenue summaries — with strict tenant isolation and verified backups.
