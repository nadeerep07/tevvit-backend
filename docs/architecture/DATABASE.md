# Database Architecture

> **Status**: Schema-per-tenant is the proposed default architecture (see [ADR-0007](../decisions/ADR-0007-schema-per-tenant-strategy.md)).

## 1. Schema Boundaries

PostgreSQL hosts three logical schema tiers within one database cluster:

1. **`platform` schema (Global Authoritative Metadata)**:
   - `organizations` (UUIDv7 `id`, `slug`, `schema_name` immutable `tenant_<hex>`, `status`, `provisioning_status`, `schema_version`, country/currency/timezone/locale, branding JSON/columns, reference config)
   - `users` (UUIDv7 `id`, email, Argon2id `password_hash`, name, phone E.164, `is_active`, `mfa_enabled`)
   - `organization_memberships` (`user_id`, `organization_id`, `role_key`, `status`, invited/accepted timestamps)
   - `platform_admins` (`user_id`, `platform_role`, `mfa_secret_encrypted`, `is_active`)
   - `sessions` (refresh token hash, family ID for reuse detection, user agent, IP, `revoked_at`, `expires_at`)
   - `subscription_plan_templates`, `subscription_agreements` (versioned commercial snapshots), `subscription_invoices`, `subscription_payments`
   - `feature_definitions`, `organization_entitlements`, `organization_usage_limits`
   - `tenant_provisioning_runs` (step status, error details, retryable state)
   - `whatsapp_integrations` (`phone_number_id` -> `organization_id` routing, encrypted access tokens, template registry)
   - `mobile_app_versions` (Android & iOS independent min/latest/force-update/maintenance configs)
   - `platform_audit_logs`

2. **`tenant_<immutable_id>` schemas (One Per Organization)**:
   - `customers` (UUIDv7 `id`, name, E.164 phone, email, `whatsapp_consent`, notes)
   - `service_categories` (UUIDv7 `id`, name, code, `custom_fields_schema` JSONB, `is_active`)
   - `reference_sequences` (`entity_type`, `scope_key` e.g. `DEFAULT` or `2026`, `last_value` — atomic counter)
   - `work_orders` (UUIDv7 `id`, `reference_id` UNIQUE, `customer_id`, `category_id`, `status`, `payment_status`, `whatsapp_mode`, item details, `custom_fields` JSONB, `version` optimistic lock, timestamps)
   - `work_order_attachments` (`work_order_id`, `s3_key`, `mime_type`, `size_bytes`, `uploaded_by`)
   - `work_order_inspections` (`work_order_id`, `is_repairable`, `findings`, `reason`, `inspected_by`, `inspected_at`)
   - `work_order_status_history` (`work_order_id`, `from_status`, `to_status`, `actor_user_id`, `actor_type`, `reason`, `created_at`)
   - `quotations` (UUIDv7 `id`, `work_order_id`, `version`, `status`, `total_minor`, `currency_code`, `expires_at`, `approved_at`, `decision_source`)
   - `quotation_line_items` (`quotation_id`, `description`, `quantity`, `unit_price_minor`, `line_total_minor`)
   - `quotation_responses` (`quotation_id`, `decision`, `source`, `webhook_message_id` UNIQUE, `actor_user_id`, `responded_at`)
   - `payments` (UUIDv7 `id`, `work_order_id`, `amount_minor`, `currency_code`, `method`, `reference`, `idempotency_key` UNIQUE, `recorded_by`, `recorded_at`)
   - `handovers` (`work_order_id`, `handover_type`, `collected_by_name`, `notes`, `handed_over_by`, `handed_over_at`)
   - `notification_records` (`work_order_id`, `event_type`, `channel`, `recipient_phone`, `template_name`, `provider_message_id`, `status`, `idempotency_key` UNIQUE, `failure_reason`, `attempt_count`)
   - `tenant_audit_logs`

3. **`jobs` / `public` River schema**:
   - Managed by `riverqueue/river` for transactional background job scheduling, retries, and dead-letter inspection.

## 2. Entity Relationship Overview

```mermaid
erDiagram
    ORGANIZATIONS ||--o{ ORGANIZATION_MEMBERSHIPS : has
    USERS ||--o{ ORGANIZATION_MEMBERSHIPS : belongs_to
    ORGANIZATIONS ||--o{ SUBSCRIPTION_AGREEMENTS : governed_by
    SUBSCRIPTION_AGREEMENTS ||--o{ SUBSCRIPTION_INVOICES : bills
    SUBSCRIPTION_INVOICES ||--o{ SUBSCRIPTION_PAYMENTS : settled_by
    ORGANIZATIONS ||--o| WHATSAPP_INTEGRATIONS : routes_to

    CUSTOMERS ||--o{ WORK_ORDERS : submits
    SERVICE_CATEGORIES ||--o{ WORK_ORDERS : classifies
    WORK_ORDERS ||--o{ WORK_ORDER_INSPECTIONS : diagnosed_by
    WORK_ORDERS ||--o{ QUOTATIONS : quoted_by
    QUOTATIONS ||--o{ QUOTATION_LINE_ITEMS : contains
    QUOTATIONS ||--o{ QUOTATION_RESPONSES : decided_by
    WORK_ORDERS ||--o{ PAYMENTS : paid_via
    WORK_ORDERS ||--o| HANDOVERS : closed_by
    WORK_ORDERS ||--o{ NOTIFICATION_RECORDS : notifies
```

## 3. Atomic Reference ID Generation

```sql
-- Executed inside the same tenant transaction as INSERT INTO work_orders
INSERT INTO reference_sequences (entity_type, scope_key, last_value)
VALUES ($1, $2, 1)
ON CONFLICT (entity_type, scope_key)
DO UPDATE SET last_value = reference_sequences.last_value + 1
RETURNING last_value;
```

- Format assembled from organization's immutable snapshot config at creation time (e.g., `AME-000001` or `SFX-2026-000001`).
- Enforced by `UNIQUE (reference_id)` on `work_orders`.
- Year-based scope keys (`2026`) reset cleanly per calendar year without colliding with prior years; changing prefix never mutates existing rows.

## 4. Database Engineering Standards

- **Primary Keys**: UUIDv7 generated server-side for monotonic B-tree locality.
- **Money**: `BIGINT` minor units + `CHAR(3)` ISO 4217 currency code. Never `FLOAT`/`DOUBLE`.
- **Timestamps**: `TIMESTAMPTZ` stored in UTC.
- **Concurrency**: Optimistic locking (`version INT NOT NULL DEFAULT 1`) on work orders/quotations + `SELECT ... FOR UPDATE` on state transitions + `UNIQUE (idempotency_key)` on payments & notifications.
- **Roles**: Separate DB roles for `tevvit_owner` (DDL/migrations), `tevvit_app` (API runtime), `tevvit_worker` (background jobs), and `tevvit_backup` (read-only dumps).
