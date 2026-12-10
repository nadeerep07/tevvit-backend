# Custom Subscription Architecture & Lifecycle

Tevvit does **not** force customers into rigid Basic/Pro/Enterprise tiers. Every organization may have an **individually negotiated subscription agreement** configured by Tevvit Super Admin.

## 1. Subscription Agreement Model

Each organization's active agreement stores an independent commercial snapshot:
- Optional reference to a standard plan template (changing the template **never** alters existing agreements).
- `recurring_price_minor` (integer minor units) + `currency_code` (ISO 4217).
- `setup_fee_minor` (one-time optional).
- `billing_interval`: `MONTHLY`, `QUARTERLY`, `ANNUAL`.
- `discount_minor` or percentage metadata + `internal_agreement_notes`.
- Dates: `trial_ends_at`, `activated_at`, `current_period_start`, `current_period_end`, `grace_ends_at`, `expires_at`.
- `version` (incremented on every commercial amendment with `effective_from` and audit log).
- **Feature Entitlements**: e.g., `whatsapp_automation`, `custom_branding`, `exports`, `mobile_app_access`.
- **Usage Limits**: `max_staff_users`, `max_branches`, `max_storage_mb`, `max_whatsapp_messages_monthly`.

## 2. Subscription State Machine

```mermaid
stateDiagram-v2
    [*] --> TRIAL
    [*] --> ACTIVE
    TRIAL --> ACTIVE : manual_activation
    TRIAL --> EXPIRED : trial_ended_unpaid
    ACTIVE --> PAYMENT_DUE : renewal_invoice_due
    PAYMENT_DUE --> ACTIVE : payment_recorded
    PAYMENT_DUE --> GRACE_PERIOD : due_date_passed
    GRACE_PERIOD --> ACTIVE : payment_recorded
    GRACE_PERIOD --> EXPIRED : grace_period_ended
    EXPIRED --> ACTIVE : renewal_recorded
    ACTIVE --> SUSPENDED : admin_suspend
    PAYMENT_DUE --> SUSPENDED : admin_suspend
    GRACE_PERIOD --> SUSPENDED : admin_suspend
    SUSPENDED --> ACTIVE : admin_restore
    ACTIVE --> CANCELLED : cancel_agreement
    EXPIRED --> CANCELLED : cancel_agreement
    SUSPENDED --> CANCELLED : cancel_agreement
```

## 3. Server-Side Entitlement Behaviour by State

| Status | Operational Reads | Operational Writes | Data Export | Owner Admin | Notes |
| :--- | :---: | :---: | :---: | :---: | :--- |
| `TRIAL` | Allowed | Allowed | Allowed | Allowed | Banner displays remaining trial days |
| `ACTIVE` | Allowed | Allowed | Allowed | Allowed | Full access within configured usage limits |
| `PAYMENT_DUE` | Allowed | Allowed | Allowed | Allowed | Non-blocking renewal reminder shown to Owner |
| `GRACE_PERIOD` | Allowed | Allowed | Allowed | Allowed | Prominent warning banner to Owner |
| `EXPIRED` *(Proposed Policy)* | **Allowed (Read-Only)** | **Blocked (`403 SUBSCRIPTION_EXPIRED`)** | **Allowed** | Renewal view only | Preserves customer records & allows export while prompting renewal; requires final founder sign-off |
| `SUSPENDED` | **Blocked (`403 ORGANIZATION_SUSPENDED`)** | **Blocked** | Admin-assisted | Blocked | Immediate administrative lock for abuse/non-compliance |
| `CANCELLED` | **Blocked** | **Blocked** | Within retention window | Blocked | Subject to documented retention/archive policy |

## 4. Phase 1 Billing Operations

- Phase 1 supports **manual subscription activation, renewal, invoice recording, and payment recording** by Tevvit Super Admin.
- Automated recurring payment gateway billing is explicitly deferred to a future phase.
- All subscription invoices and payments are stored in the global `platform` schema, strictly separate from shop customer payments.
