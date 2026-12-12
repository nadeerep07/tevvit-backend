# ADR-0021: Manual SaaS Subscription Billing, External Payment Verification & Cross-Currency Reconciliation

- **Decision ID**: `ADR-0021`
- **Title**: Manual SaaS Subscription Billing, External Payment Verification & Cross-Currency Reconciliation
- **Date**: 2026-12-12
- **Status**: **Accepted** (Expands and supersedes [ADR-0015](ADR-0015-manual-phase-1-billing.md) for Phase D SaaS Billing & Payment Collection)

## Context

Tevvit is currently an independently operated software brand and is **not yet incorporated as a UAE LLC or free-zone company**, nor does it hold a UAE corporate bank account or merchant payment gateway. Requiring Stripe, PayPal, or a UAE payment gateway for initial commercial delivery would block first-client onboarding. At the same time, Tevvit requires a complete, auditable, multi-currency SaaS billing ledger rather than ad-hoc spreadsheets.

## Options Considered

1. **Wait for UAE LLC incorporation & merchant gateway onboarding before building SaaS billing**: Unacceptable delay to commercial operations.
2. **Ad-hoc manual status toggling without invoices, receipts, or reconciliation**: Fails commercial transparency, auditability, and multi-currency tracking.
3. **Invoice-based SaaS billing with configurable external payment instructions, customer payment reporting, atomic admin verification, and cross-currency reconciliation (Selected)**: Delivers a complete Phase D billing system with a provider-independent `BillingPaymentProvider` abstraction ready for future gateways.

## Selected Decision

1. **Manual External Payment Collection First**:
   - Online checkout and automated recurring card charging are **not required** for initial release. No unapproved gateway SDKs (Stripe, PayPal, Telr, Network International) will be integrated or hardcoded.
   - Owner Admin MUST NOT display a nonfunctional "Pay Now" button; until a gateway is enabled, primary actions are **View Payment Instructions**, **Report Payment**, and **Download Invoice**.
2. **Strict Separation of Financial Domains**:
   - Platform SaaS subscription billing (`platform.*`) and tenant repair-shop customer payments (`<tenant_schema>.payments`) remain strictly separate schemas, ledgers, APIs, and metrics. Tevvit never collects or holds repair shop customer funds.
3. **Separation of Customer Payment Reports vs. Confirmed Ledger Records**:
   - Organization owners may submit external payment reports (`PENDING_VERIFICATION` -> `VERIFIED` | `REJECTED` | `CANCELLED`).
   - Submitting a report or uploading proof **never** marks an invoice as `PAID`. Only an authorized platform administrator may confirm receipt of funds (either by verifying a customer submission or recording a confirmed payment independently).
   - Verification executes **atomically** in PostgreSQL (idempotent): creates the confirmed payment record, allocates funds to invoice(s), updates balance & invoice status (`PARTIALLY_PAID` / `PAID`), generates an immutable receipt, applies subscription renewal/access rules, and writes a `platform.audit_logs` entry.
4. **Integer Minor-Unit Cross-Currency Reconciliation**:
   - Supports invoices issued in one currency (e.g., `AED`) and settled in another (e.g., `INR`) via explicit reconciliation fields (`invoice_currency`, `invoice_amount_minor`, `allocated_invoice_amount_minor`, `original_payment_currency`, `original_payment_amount_minor`, `settlement_currency`, `settlement_amount_minor`, `exchange_rate_micros` or decimal string, `provider_fee_minor`, `transaction_reference`).
   - Zero floating-point arithmetic; invoices are never auto-settled from estimated FX rates.
5. **Configurable Legal Issuer & Payment Instructions**:
   - Trading brand is `Tevvit`. Legal service provider name, address, contact, registration/tax identifiers, tax treatment, and payment instructions are database-configurable.
   - **Prohibited**: Hardcoding or falsely displaying UAE LLC registration, UAE trade licence, UAE VAT/TRN, or an unconfigured UAE corporate bank account. Development invoices must be clearly marked as test/draft.
   - Payment instructions are shared only with authorized authenticated customers (never publicly) and support organization-specific overrides.
6. **Sensitive Payment Proof Storage**:
   - Payment proof documents are sensitive financial records, never public product photography. Until an approved private document storage policy (authenticated private storage, retention limits, strict type/size validation, no public URLs, full audit trail) is enabled, transaction references and manual reconciliation are sufficient.
7. **Subscription Access Policy**:
   - Administrative security suspension (`SUSPENDED`) remains strictly distinct from overdue/unpaid invoices (`GRACE_PERIOD` / `EXPIRED`). Never auto-suspend immediately on missed payment without an approved commercial policy; always preserve tenant records.
8. **Future Payment Gateway Readiness**:
   - All billing collection flows sit behind a provider-independent `BillingPaymentProvider` interface (`manual_external` initially), so future hosted checkout, payment links, webhooks, and refunds reuse the exact same invoices, allocations, receipts, and ledger tables.

## Consequences

- Incorporated into **Phase D** scope without interrupting **Phase B** fundamental corrections or **Phase C** Mobile PWA delivery.
- Full technical specification lives in [SAAS_BILLING_AND_PAYMENT_COLLECTION.md](../architecture/SAAS_BILLING_AND_PAYMENT_COLLECTION.md).
