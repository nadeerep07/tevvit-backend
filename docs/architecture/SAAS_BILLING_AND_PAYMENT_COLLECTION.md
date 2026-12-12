# Tevvit SaaS Subscription Billing & Manual Payment Collection Specification (Phase D)

> **Authority**: Governed by [ADR-0021](../decisions/ADR-0021-manual-saas-billing-and-external-payment-verification.md) and [ADR-0013](../decisions/ADR-0013-custom-subscription-agreements.md). Supersedes any assumption that an online payment gateway is required for initial commercial launch.

## 1. Domain Boundaries

| Domain | Schema / Scope | Purpose | Ledger Separation |
| :--- | :--- | :--- | :--- |
| **Platform SaaS Billing** | `platform.*` | Tevvit subscription agreements, SaaS invoices, external payment reports, verified payments, receipts, credit notes | Strictly isolated from tenant operations |
| **Tenant Operational Payments** | `<tenant_schema>.payments` | Repair shop customer payments (cash, external card terminal, bank transfer) recorded by shop staff | Tevvit never collects or holds shop customer funds |

## 2. Core Entities (Platform Schema — Phase D Migration)

1. **`platform.billing_issuer_profiles`**:
   - Configurable legal issuer details: `trading_name` (default `"Tevvit"`), `legal_provider_name`, `business_address`, `contact_email`, `contact_phone`, `registration_id` (nullable), `tax_registration_id` (nullable), `tax_treatment` (`NONE` / configurable), `is_test_mode`, `is_active`.
   - **Rule**: Never hardcode UAE LLC, UAE free-zone, UAE VAT/TRN, or fictional UAE bank details.
2. **`platform.payment_instruction_methods`**:
   - Configurable external payment channels: `method_name`, `beneficiary_name`, `bank_name`, `account_details`, `swift_bic`, `supported_currencies` (ISO 4217 array), `reference_instructions`, `additional_guidance`, `organization_id` (nullable — global default or org-specific override), `is_active`.
   - **Visibility**: Authorized authenticated organization owners/managers and platform admins only. Never exposed on public endpoints.
3. **`platform.saas_invoices` & `platform.saas_invoice_line_items`**:
   - Unique sequential `invoice_number` (e.g., `TVT-INV-2026-00001`), `organization_id`, `subscription_agreement_id` (nullable for manual/setup invoices), `invoice_type` (`RECURRING` | `SETUP_FEE` | `MANUAL`), `currency`, `subtotal_minor`, `discount_minor`, `tax_minor`, `total_minor`, `paid_minor`, `credited_minor`, `balance_due_minor`, `status` (`DRAFT` | `ISSUED` | `PARTIALLY_PAID` | `PAID` | `OVERDUE` | `VOID`), `issued_at`, `due_at`, `issuer_snapshot_json`, `notes`, `idempotency_key`.
4. **`platform.saas_payment_submissions`** (Customer-Reported Payments):
   - Submitted by authorized Organization Owner: `organization_id`, `invoice_id`, `reported_amount_minor`, `reported_currency`, `payment_method_name`, `transaction_reference`, `payment_date`, `proof_media_asset_id` (nullable, private storage only), `notes`, `status` (`PENDING_VERIFICATION` | `VERIFIED` | `REJECTED` | `CANCELLED`), `submitted_by_user_id`, `reviewed_by_user_id`, `reviewed_at`, `rejection_reason`, `idempotency_key`.
   - Duplicate `(organization_id, transaction_reference)` protection on active/verified submissions.
5. **`platform.saas_confirmed_payments` & `platform.saas_payment_allocations`** (Authoritative Ledger):
   - Created **only** by an authorized platform administrator (either by verifying a submission or recording an external payment directly without a customer submission).
   - Cross-currency reconciliation columns (integer minor units only, zero floats):
     - `invoice_currency`, `allocated_invoice_amount_minor`
     - `original_payment_currency`, `original_payment_amount_minor`
     - `settlement_currency`, `settlement_amount_minor`
     - `exchange_rate_display` (string/fixed-point decimal, never float math), `bank_fee_minor`, `exchange_difference_minor`
     - `provider` (`manual_external` initially; extensible for future gateways), `transaction_reference`, `receipt_number`, `verified_by_user_id`, `verified_at`, `idempotency_key`.
6. **`platform.saas_credit_notes`**:
   - Controlled financial adjustments & complimentary period credits linked to `invoice_id` with reason, amount in minor units, and immutable audit trail.

## 3. Atomic Payment Verification Lifecycle

When Super Admin verifies a `PENDING_VERIFICATION` submission (or records a direct manual payment), a single PostgreSQL transaction:
1. Checks `idempotency_key` to prevent duplicate confirmed payments.
2. Locks the target `saas_invoices` row (`SELECT ... FOR UPDATE`).
3. Inserts `saas_confirmed_payments` + `saas_payment_allocations` (recording exact invoice-currency allocated amount and optional INR/other settlement metadata).
4. Recomputes `paid_minor` and `balance_due_minor`; transitions invoice status to `PARTIALLY_PAID` or `PAID`.
5. Generates an immutable receipt record (`receipt_number`).
6. Marks the linked `saas_payment_submissions` row as `VERIFIED` (if originated from a customer report).
7. Updates subscription period/status only according to approved commercial rules (never auto-suspending unrelated accounts).
8. Writes an entry to `platform.audit_logs`.

## 4. Application Responsibilities (Phase D)

### Super Admin (`apps/super-admin`)
- Manage subscription agreements, recurring/manual/setup invoices, discounts, credit notes, overdue visibility, grace periods, and complimentary periods.
- Configure Legal Issuer Profile and Payment Instruction Methods (global + org-specific).
- Review `PENDING_VERIFICATION` customer payment reports (Verify with reconciliation details or Reject with reason) AND record confirmed payments directly.
- Download invoices & confirmed receipts.

### Owner Admin (`apps/owner-admin`)
- Dedicated **Subscription & Billing** section showing current plan, price, billing frequency, next billing date, status, purchased features, usage limits, outstanding & historical invoices, downloadable invoices & confirmed receipts, payment instructions, and payment verification status.
- **Primary actions**: `View Payment Instructions`, `Report Payment`, `Download Invoice`. **No nonfunctional "Pay Now" button.**

## 5. Provider-Independent Gateway Abstraction

```go
type BillingPaymentProvider interface {
    Name() string // "manual_external" initially
    SupportsAutomatedCheckout() bool
    // Future methods: CreateCheckoutSession, VerifyWebhook, RefundPayment
}
```
All future payment gateways plug into `BillingPaymentProvider` while reusing `saas_invoices`, `saas_confirmed_payments`, `saas_payment_allocations`, and receipts without losing historical payment records.

## 6. Phase D Verification Matrix

Must be verified with automated Go + live PostgreSQL tests and browser QA before Phase D acceptance:
1. Recurring, manual, and setup-fee invoice generation (idempotent).
2. Direct Super Admin manual payment recording (without customer proof).
3. Owner Admin customer-reported payment submission (`PENDING_VERIFICATION` does NOT mark invoice paid).
4. Super Admin payment verification (atomic ledger, balance, receipt, audit log) and rejection.
5. Partial payment allocation and subsequent full settlement.
6. Duplicate transaction reference & idempotency-key prevention.
7. Cross-currency reconciliation (`AED` invoice settled in `INR` with bank fees, integer minor units only).
8. Credit notes and controlled financial adjustments.
9. Receipt & invoice generation with configurable issuer (zero false UAE LLC / TRN claims).
10. Subscription renewal & grace-period behavior distinct from administrative suspension.
11. Strict RBAC (owners cannot verify payments or edit platform billing config; tenants cannot access other orgs' invoices).
12. Persistence across actual Go API process restarts.
