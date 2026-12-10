# Business Rules & Domain Invariants

All rules in this document are **authoritatively enforced by the Go backend**. Frontend applications reflect these rules in UX, never as the sole enforcement layer.

## 1. Tenant & Organization Invariants

- **BR-01 (Strict Tenant Isolation)**: Every operational entity belongs to exactly one organization (tenant). Cross-tenant reads, writes, or object access are unconditionally forbidden.
- **BR-02 (Provisioning Gate)**: An organization cannot be set to `ACTIVE` until its tenant schema is provisioned, migrated to the current tenant schema version, and seeded with default roles/categories.
- **BR-03 (Immutable Schema Identity)**: Tenant schema names (`tenant_<immutable_id>`) are generated internally and never change when an organization is renamed.
- **BR-04 (Multi-Org Switching)**: A user with memberships in multiple organizations may only switch to organizations where they hold an active membership and the organization is accessible.

## 2. Reference ID Invariants

- **BR-05 (Immutable Public References)**: Changing an organization's name, prefix, or format settings must never rewrite historical work order, quotation, or receipt references.
- **BR-06 (Atomic Uniqueness)**: Sequence counters increment atomically inside PostgreSQL transactions (`INSERT ... ON CONFLICT DO UPDATE ... RETURNING`) and are enforced by unique constraints. `SELECT MAX(...) + 1` is prohibited.
- **BR-07 (Key Separation)**: Internal foreign keys and API path identifiers use immutable UUIDv7 primary keys; human-readable references are display/search keys.

## 3. Work Order & Quotation Invariants

- **BR-08 (Approval Before Service)**: Service work (`SERVICE_IN_PROGRESS`) must not begin without a valid recorded approval (structured WhatsApp approval, staff-recorded phone/in-person approval, or pre-approval at registration) when approval is required.
- **BR-09 (Immutable Quotation Versions)**: Revising an estimate creates a new quotation version (`version = previous + 1`) and marks the prior quotation `SUPERSEDED`. Prior approved or rejected quotation records are never overwritten.
- **BR-10 (No Stale Quotation Decisions)**: Responses to `SUPERSEDED`, `EXPIRED`, `APPROVED`, or `REJECTED` quotations must be rejected without mutating the work order.
- **BR-11 (Rejected != Completed)**: A rejected quotation transitions to `CUSTOMER_REJECTED` / `RETURN_PENDING`, never `READY_FOR_COLLECTION` or `DELIVERED` as a completed repair.
- **BR-12 (Handover Required for Closure)**: A non-repairable or rejected item is not closed until physical return/handover is recorded. A repaired item is not closed until collection/handover is confirmed.

## 4. Financial & Payment Invariants

- **BR-13 (Separate Payment Status)**: Payment status (`UNPAID`, `PARTIALLY_PAID`, `PAID`, `REFUNDED`, `WAIVED`) is tracked independently from repair/work order status.
- **BR-14 (Exact Minor Units)**: All monetary amounts are stored as 64-bit integers in currency minor units (e.g., fils for AED, paise for INR) alongside an ISO 4217 currency code. Floating-point money is forbidden.
- **BR-15 (Append-Only Financial Audit)**: Recorded payments are never silently overwritten or hard-deleted. Adjustments or reversals are recorded as explicit compensating entries with actor and reason.
- **BR-16 (Ledger Separation)**: Shop customer payments live in the tenant schema; Tevvit SaaS subscription invoices/payments live in the global platform schema.
- **BR-17 (No Cross-Currency Summation)**: Dashboards and reports must never add monetary totals across different currencies without an explicit, documented conversion mechanism.

## 5. WhatsApp & Communication Invariants

- **BR-18 (Configuration Hierarchy)**: Platform entitlement -> Organization settings -> Individual work order override -> Customer consent/provider rules. Lower levels can restrict further, never bypass a higher-level disable.
- **BR-19 (No Free-Text Approvals)**: Only valid, signature-verified, version-bound interactive quick-reply button payloads may automatically approve or reject a quotation. Plain text like "OK" or "Yes" is never treated as approval.
- **BR-20 (Sender Isolation)**: A tenant's WhatsApp notifications must only be sent using that tenant's verified WhatsApp Business sender configuration.
- **BR-21 (Non-Blocking Delivery)**: External WhatsApp API failures or timeouts must never roll back or corrupt work order state transitions.

## 6. Subscription & Entitlement Invariants

- **BR-22 (Owner Immutability of Commercial Terms)**: Shop Owners may view their subscription, invoices, and usage, but cannot modify their negotiated price, billing interval, entitlements, or usage limits.
- **BR-23 (Snapshot Independence)**: Modifying a default plan template never alters existing organizations' negotiated subscription agreements.
