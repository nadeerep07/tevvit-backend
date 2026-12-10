# Phase 1 Scope — Tevvit Platform

> **Delivery Window**: December 10 – December 19, 2026 (10-day client delivery commitment for primary Web/PWA; Flutter developed in parallel).

## 1. In-Scope (Must Deliver for Phase 1)

### Core Platform & Security
- Secure authentication (Argon2id, short-lived JWT, rotating revocable refresh tokens, HttpOnly cookies + CSRF for web, secure storage for Flutter, invitation activation).
- Multi-tenant organization onboarding & automated schema-per-tenant provisioning with status tracking and safe retry.
- Organization-level RBAC (`Owner`, `Manager`, `Receptionist`, `Technician`) + Platform Super Admin boundary.
- Dynamic post-auth organization branding (logo, primary/secondary/accent colours with contrast validation, Tevvit fallback).
- Customizable atomic reference IDs (`prefix`, `padding`, optional `year`/`branch`).

### Operational Workflows (Shop Web/PWA + Flutter)
- Customer search, registration, E.164 phone normalization, WhatsApp consent.
- Rapid work order registration with item details, service category, photos (private S3 presigned upload), notes, and per-order notification mode.
- Work order listing, search, status filtering, and detail timeline.
- Inspection workflow (repairable vs. service not possible).
- Versioned quotations (create, revise without overwriting prior history).
- Customer approval & rejection via structured WhatsApp buttons, phone call (staff-recorded), in-person (staff-recorded), or pre-approved at registration.
- Service progress updates, technician assignment, and Ready for Collection transition.
- Payment recording (full, partial, payment method, reference, outstanding balance, idempotent recording).
- Collection/handover confirmation and non-repairable/rejected item return tracking.

### Optional WhatsApp Automation
- Meta WhatsApp Business Cloud API integration with per-shop sender configuration.
- 5 core notification events: Registration Confirmation, Quotation, Revised Quotation, Service Not Possible, Ready for Collection.
- Communication modes: Automatic, Manual, Disabled (full workflow works with WhatsApp off).
- Structured quick-reply Approve/Reject webhook processing with signature verification, deduplication, version/expiry validation, and transactional state updates.
- Delivery status tracking (`QUEUED`, `SENT`, `DELIVERED`, `READ`, `FAILED`) via PostgreSQL background queue.

### Administration & Subscriptions
- Shop Owner Admin (inside Shop Web): overview dashboard, revenue/work order metrics, staff & roles, service categories, branding, WhatsApp defaults, subscription view, audit logs, exports.
- Tevvit Super Admin (separate Next.js app): platform dashboard, org onboarding & provisioning, custom subscription agreements, manual subscription activation/renewal/payment recording, feature entitlements, usage limits, mobile version config (`GET /api/v1/app-config`).

## 2. Explicitly Deferred (Out of Scope for Phase 1)

> **Rule**: A UI element appearing in a Stitch design exploration does **not** automatically make it a Phase 1 deliverable.

- Unrestricted custom workflow-builder engine.
- Automated recurring payment gateway billing (Stripe/Telr/etc.).
- WhatsApp chat inbox, free-text composers, conversational bots, AI replies, incoming voice/media handling.
- Full offline work order synchronization (Phase 1 provides clear offline UI states without queuing mutations offline).
- Spare parts inventory management & procurement.
- Full double-entry accounting / VAT ledger.
- Advanced multi-branch transfer operations (architecture includes optional branch reference component for future readiness).
- Complex BI / custom report builder.
- Additional vertical-specific modules beyond configurable categories + validated `JSONB` custom fields.
