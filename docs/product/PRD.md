# Product Requirements Document (PRD) — Tevvit Service Operations Management Platform

> **Version**: 1.0 (Baseline consolidated from Master Initialization Brief — original client discovery notes not present in workspace)
> **Owner**: Product Manager (`product-manager`)
> **Last Updated**: 2026-12-10

## 1. Executive Summary

Tevvit (`tevvit.com` — *Make better happen.*) is a commercial, multi-tenant **Service Operations Management Platform** (SaaS) built to digitize the complete operational lifecycle of service businesses.

The first confirmed customer operates an **electronics and home appliance repair business in the UAE**, replacing a manual sticker-based workflow with centralized work order tracking, inspection management, versioned quotations, structured WhatsApp or manual customer approvals, payment tracking, and collection/handover management.

The platform is owned by Tevvit and architected as a reusable subscription SaaS product capable of onboarding multiple independent businesses across service industries (appliance repair, mobile/computer service centers, automobile workshops, maintenance and equipment servicing).

## 2. Requirement Classification Matrix

| Requirement | Classification | Notes |
| :--- | :--- | :--- |
| Replace manual stickers, forgotten calls, untracked approvals & payments | **Original Client Requirement** | Core pain points for UAE appliance repair client |
| Work order intake, inspection, quotation, approval, repair, payment, handover | **Original Client Requirement** | End-to-end operational flow |
| Optional automated WhatsApp notifications + structured Approve/Reject buttons | **Founder-Confirmed Requirement** | Meta Cloud API; no chat inbox or free-text approval |
| Multi-tenant SaaS with custom subscriptions, dynamic branding & Super Admin | **Founder-Confirmed Requirement** | Commercial Tevvit SaaS product |
| Parallel Next.js Shop Web/PWA + Owner Admin + Super Admin + Flutter mobile app | **Founder-Confirmed Requirement** | Single shared Go backend + OpenAPI v1 |
| Customizable per-shop human-readable reference IDs (`AME-000001`, etc.) | **Founder-Confirmed Requirement** | Separate from internal UUIDv7 primary keys |
| Schema-per-tenant PostgreSQL isolation | **Architectural Recommendation (Pending ADR Ratification)** | Default proposed per founder preference (ADR-0007) |
| Read-only access + data export on ordinary subscription expiry | **Proposed Policy (Pending Founder Approval)** | Safer than hard lockout of customer records |
| Full workflow builder, automated recurring billing, inventory, accounting | **Future Feature (Deferred)** | Explicitly excluded from Phase 1 |
| Final commercial sub-brand name & mobile bundle IDs | **Unresolved Decision** | Provisional `com.tevvit.app` used for scaffolding |

## 3. Target Personas & Applications

1. **Receptionist** (Shop Web / Mobile): Rapidly registers customers and work orders, captures item photos, records in-person/phone approvals, collects payments, and confirms handover.
2. **Technician** (Shop Web / Mobile): Views assigned work orders, records inspection findings/feasibility, creates quotations, updates service progress, and logs internal notes.
3. **Shop Manager** (Shop Web / Mobile): Oversees daily operations, reassigns technicians, handles revised quotations, monitors delayed orders, and records payments.
4. **Shop Owner** (Shop Web Owner Admin + Mobile): Has operational visibility plus business administration (revenue/performance dashboards, team/role management, service categories, branding, WhatsApp defaults, subscription visibility, audit logs, exports).
5. **Tevvit Super Admin** (Separate Super Admin Web App): Onboards organizations, configures negotiated subscriptions, feature entitlements, usage limits, branding, WhatsApp integrations, mobile version policies, and monitors platform health.

## 4. Core Functional Modules (Phase 1)

- **Authentication & Multi-Organization Switching**: Email/password (Argon2id), short-lived JWT + rotating refresh tokens, invitation-based onboarding, session revocation, multi-org switcher without cross-tenant leakage.
- **Customer Management**: Fast search by phone (E.164) or name, new customer registration, communication preferences, WhatsApp consent tracking.
- **Work Order Lifecycle**: Registration with atomic custom reference ID, item metadata + photos + custom JSONB fields, inspection & feasibility, versioned quotations, structured WhatsApp or manual approval, service progress, completion, payment recording (full/partial), and item handover/return closure.
- **WhatsApp Automation (Optional)**: Per-tenant Cloud API sender, 4-level configuration hierarchy (Platform -> Org -> Work Order -> Consent), approved templates, structured interactive quick-reply buttons, delivery tracking, cost visibility.
- **Shop Owner Administration**: Role-gated routes inside Shop Web for dashboards, staff, roles, service categories, branding, WhatsApp settings, subscription view, audit logs, and CSV/PDF exports.
- **Tevvit Super Admin**: Separate Next.js app for onboarding + provisioning state tracking, custom subscriptions, manual invoicing/payments, entitlements, usage limits, mobile version management, and platform health.

## 5. Non-Functional Requirements

- **Tenant Security**: Zero cross-tenant data leakage; strict backend authorization; tenant-scoped S3 prefixes; automated cross-tenant isolation tests.
- **Usability**: Ordinary shop staff with minimal technical background must complete intake in < 60 seconds; responsive across `390px`, `768px`, `1280px`, and `1440px`.
- **Localization**: Multi-country from Day 1 (initial: UAE / AED / `Asia/Dubai` / `+971`; ready for India / INR / `Asia/Kolkata` / `+91` and Arabic/RTL).
- **Backward Compatibility**: Mobile apps continue operating across backend releases via `/api/v1` compatibility guarantees and expand-and-contract DB migrations.
- **Cost Discipline**: Lean modular monolith and cost-conscious AWS hosting appropriate for initial commercial launch.
