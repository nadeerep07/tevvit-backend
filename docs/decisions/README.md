# Architectural Decision Records (ADRs)

> **Policy**: Once an ADR is `Accepted`, never silently overwrite it. To change an accepted decision, create a new ADR that explicitly supersedes the previous one.

## Index

| ID | Title | Status | Date |
| :--- | :--- | :--- | :--- |
| [ADR-0001](ADR-0001-go-backend.md) | Go as Centralized Backend Language | Accepted | 2026-12-10 |
| [ADR-0002](ADR-0002-postgresql-database.md) | PostgreSQL as Primary Authoritative Database | Accepted | 2026-12-10 |
| [ADR-0003](ADR-0003-modular-monolith.md) | Modular Monolith Backend Architecture | Accepted | 2026-12-10 |
| [ADR-0004](ADR-0004-monorepo-structure.md) | Monorepo Repository Structure (`tevvit-platform`) | Superseded by ADR-0017 | 2026-12-10 |
| [ADR-0005](ADR-0005-nextjs-web-applications.md) | Next.js for Shop Web/Owner Admin and Super Admin | Partially Superseded by ADR-0018 | 2026-12-10 |
| [ADR-0006](ADR-0006-flutter-with-bloc.md) | Flutter with `flutter_bloc` for Parallel Mobile App | Accepted | 2026-12-10 |
| [ADR-0007](ADR-0007-schema-per-tenant-strategy.md) | Schema-per-Tenant Multi-Tenancy Strategy | **Proposed** | 2026-12-10 |
| [ADR-0008](ADR-0008-api-versioning-compatibility.md) | URI-Versioned REST API (`/api/v1`) & Compatibility | Accepted | 2026-12-10 |
| [ADR-0009](ADR-0009-postgres-background-jobs.md) | PostgreSQL-Backed Background Job Queue (River) | Accepted | 2026-12-10 |
| [ADR-0010](ADR-0010-authentication-session-strategy.md) | Argon2id + Short-Lived JWT + Rotating Refresh Tokens | Accepted | 2026-12-10 |
| [ADR-0011](ADR-0011-aws-infrastructure-direction.md) | Cost-Conscious AWS Infrastructure Direction | **Partially Superseded by ADR-0020 (Media Storage)** | 2026-12-10 |
| [ADR-0012](ADR-0012-dynamic-tenant-branding.md) | Dynamic Post-Auth Organization Branding | Accepted | 2026-12-10 |
| [ADR-0013](ADR-0013-custom-subscription-agreements.md) | Individually Negotiated Custom Subscriptions | Accepted | 2026-12-10 |
| [ADR-0014](ADR-0014-optional-per-order-whatsapp.md) | Optional Per-Order WhatsApp Automation (No Chat Inbox) | Accepted | 2026-12-10 |
| [ADR-0015](ADR-0015-manual-phase-1-billing.md) | Manual Phase 1 Subscription Billing & Activation | Expanded by ADR-0021 | 2026-12-10 |
| [ADR-0016](ADR-0016-shared-openapi-contracts.md) | Shared OpenAPI v1 Contract as Single Source of Truth | Accepted | 2026-12-10 |
| [ADR-0017](ADR-0017-three-independent-repositories.md) | Three Independent Git Repositories Inside Shared Workspace | Accepted | 2026-12-10 |
| [ADR-0018](ADR-0018-independent-owner-admin-app.md) | Independent Next.js Application for Shop Owner Administration | Accepted | 2026-12-10 |
| [ADR-0019](ADR-0019-customer-tracking-portal-and-channel-independent-notifications.md) | Independent Customer Tracking Portal (`track.tevvit.com`) & Channel-Independent Notification Architecture | Accepted | 2026-12-11 |
| [ADR-0020](ADR-0020-cloudinary-media-storage-adapter.md) | Provider-Independent Media Storage Architecture with Cloudinary as Initial Adapter | Accepted | 2026-12-12 |
| [ADR-0021](ADR-0021-manual-saas-billing-and-external-payment-verification.md) | Manual SaaS Subscription Billing, External Payment Verification & Cross-Currency Reconciliation | Accepted | 2026-12-12 |

## ADR Template

Every ADR uses: `Decision ID`, `Title`, `Date`, `Status`, `Context`, `Options Considered`, `Selected Decision`, `Justification`, `Consequences`, `Risks`, and `Follow-Up Requirements`.
