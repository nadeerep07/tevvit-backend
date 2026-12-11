-- +goose Up
-- Tevvit Per-Tenant Operational Workflow Tables (Executed inside SET LOCAL search_path TO tenant_<hex>, pg_catalog)
-- Expand-only migration: preserves all existing /api/v1 columns and adds operational workflow tables.

ALTER TABLE quotations ADD COLUMN IF NOT EXISTS service_charge_minor BIGINT NOT NULL DEFAULT 0 CHECK (service_charge_minor >= 0);
ALTER TABLE quotations ADD COLUMN IF NOT EXISTS parts_charge_minor BIGINT NOT NULL DEFAULT 0 CHECK (parts_charge_minor >= 0);
ALTER TABLE quotations ADD COLUMN IF NOT EXISTS discount_minor BIGINT NOT NULL DEFAULT 0 CHECK (discount_minor >= 0);
ALTER TABLE quotations ADD COLUMN IF NOT EXISTS tax_minor BIGINT NOT NULL DEFAULT 0 CHECK (tax_minor >= 0);
ALTER TABLE quotations ADD COLUMN IF NOT EXISTS notes TEXT;
ALTER TABLE quotations ADD COLUMN IF NOT EXISTS decided_by UUID;

CREATE TABLE IF NOT EXISTS inspections (
    id UUID PRIMARY KEY,
    work_order_id UUID NOT NULL REFERENCES work_orders(id),
    physical_condition TEXT NOT NULL,
    findings TEXT NOT NULL,
    diagnostic_notes TEXT,
    repair_feasible BOOLEAN NOT NULL DEFAULT TRUE,
    assigned_technician_id UUID,
    estimated_completion_at TIMESTAMPTZ,
    recorded_by UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_inspections_work_order_id
    ON inspections (work_order_id);

CREATE TABLE IF NOT EXISTS handovers (
    id UUID PRIMARY KEY,
    work_order_id UUID NOT NULL REFERENCES work_orders(id),
    handover_type TEXT NOT NULL CHECK (handover_type IN ('DELIVERED', 'RETURNED_UNREPAIRED', 'CANCELLED_RETURN')),
    recipient_name TEXT NOT NULL,
    customer_acknowledged BOOLEAN NOT NULL DEFAULT FALSE,
    notes TEXT,
    handed_over_by UUID NOT NULL,
    handed_over_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_handovers_work_order_id
    ON handovers (work_order_id);

-- Stores durable provider asset identifiers and metadata only; never persist temporary/signed delivery URLs.
CREATE TABLE IF NOT EXISTS media_assets (
    id UUID PRIMARY KEY,
    work_order_id UUID NOT NULL REFERENCES work_orders(id),
    entity_type TEXT NOT NULL CHECK (entity_type IN ('WORK_ORDER_INTAKE', 'INSPECTION', 'HANDOVER', 'QUOTATION', 'GENERAL')),
    provider TEXT NOT NULL CHECK (provider IN ('CLOUDINARY', 'S3')),
    provider_asset_id TEXT NOT NULL,
    public_id TEXT NOT NULL,
    resource_type TEXT NOT NULL CHECK (resource_type IN ('IMAGE', 'VIDEO', 'RAW')),
    mime_type TEXT NOT NULL,
    bytes_size BIGINT NOT NULL CHECK (bytes_size >= 0),
    is_public BOOLEAN NOT NULL DEFAULT FALSE,
    uploaded_by UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at TIMESTAMPTZ
);

CREATE INDEX IF NOT EXISTS idx_media_assets_work_order_id
    ON media_assets (work_order_id);
CREATE INDEX IF NOT EXISTS idx_media_assets_provider_asset_id
    ON media_assets (provider, provider_asset_id);

CREATE TABLE IF NOT EXISTS tracking_tokens (
    id UUID PRIMARY KEY,
    work_order_id UUID NOT NULL REFERENCES work_orders(id),
    token_hash TEXT NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    created_by UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_tracking_tokens_work_order_id
    ON tracking_tokens (work_order_id);

CREATE TABLE IF NOT EXISTS notification_outbox (
    id UUID PRIMARY KEY,
    event_type TEXT NOT NULL,
    channel TEXT NOT NULL CHECK (channel IN ('WHATSAPP', 'EMAIL', 'SMS', 'PUSH')),
    work_order_id UUID REFERENCES work_orders(id),
    recipient_e164 TEXT NOT NULL,
    payload_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    status TEXT NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING', 'PROCESSING', 'SENT', 'DELIVERED', 'FAILED', 'DEAD_LETTER')),
    idempotency_key TEXT NOT NULL UNIQUE,
    attempt_count INTEGER NOT NULL DEFAULT 0 CHECK (attempt_count >= 0),
    last_error TEXT,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_notification_outbox_status_next_attempt
    ON notification_outbox (status, next_attempt_at);
CREATE INDEX IF NOT EXISTS idx_notification_outbox_work_order_id
    ON notification_outbox (work_order_id);

-- +goose Down
DROP TABLE IF EXISTS notification_outbox;
DROP TABLE IF EXISTS tracking_tokens;
DROP TABLE IF EXISTS media_assets;
DROP TABLE IF EXISTS handovers;
DROP TABLE IF EXISTS inspections;

ALTER TABLE quotations DROP COLUMN IF EXISTS decided_by;
ALTER TABLE quotations DROP COLUMN IF EXISTS notes;
ALTER TABLE quotations DROP COLUMN IF EXISTS tax_minor;
ALTER TABLE quotations DROP COLUMN IF EXISTS discount_minor;
ALTER TABLE quotations DROP COLUMN IF EXISTS parts_charge_minor;
ALTER TABLE quotations DROP COLUMN IF EXISTS service_charge_minor;
