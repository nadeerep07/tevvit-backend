-- +goose Up
-- Tevvit Per-Tenant Schema Migration Template (Executed inside SET LOCAL search_path TO tenant_xxxx, pg_catalog)

CREATE TABLE IF NOT EXISTS reference_sequences (
    entity_type TEXT NOT NULL,
    scope_key TEXT NOT NULL,
    last_value BIGINT NOT NULL DEFAULT 0,
    PRIMARY KEY (entity_type, scope_key)
);

CREATE TABLE IF NOT EXISTS customers (
    id UUID PRIMARY KEY,
    full_name TEXT NOT NULL,
    phone_e164 TEXT NOT NULL,
    email TEXT,
    whatsapp_consent BOOLEAN NOT NULL DEFAULT FALSE,
    notes TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_customers_phone_e164 ON customers (phone_e164);

CREATE TABLE IF NOT EXISTS service_categories (
    id UUID PRIMARY KEY,
    name TEXT NOT NULL UNIQUE,
    code TEXT NOT NULL UNIQUE,
    custom_fields_schema JSONB NOT NULL DEFAULT '{}'::jsonb,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS work_orders (
    id UUID PRIMARY KEY,
    reference_id TEXT NOT NULL UNIQUE,
    customer_id UUID NOT NULL REFERENCES customers(id),
    category_id UUID NOT NULL REFERENCES service_categories(id),
    assigned_technician_id UUID,
    status TEXT NOT NULL DEFAULT 'RECEIVED' CHECK (status IN (
        'RECEIVED', 'UNDER_INSPECTION', 'SERVICE_NOT_POSSIBLE',
        'AWAITING_CUSTOMER_APPROVAL', 'APPROVED_WAITING_FOR_SERVICE',
        'SERVICE_IN_PROGRESS', 'READY_FOR_COLLECTION', 'CUSTOMER_REJECTED',
        'RETURN_PENDING', 'DELIVERED', 'CLOSED', 'CANCELLED'
    )),
    payment_status TEXT NOT NULL DEFAULT 'UNPAID'
        CHECK (payment_status IN ('UNPAID', 'PARTIALLY_PAID', 'PAID', 'REFUNDED', 'WAIVED')),
    whatsapp_mode TEXT NOT NULL DEFAULT 'AUTO'
        CHECK (whatsapp_mode IN ('AUTO', 'MANUAL', 'DISABLED')),
    item_name TEXT NOT NULL,
    brand TEXT,
    model TEXT,
    serial_number TEXT,
    reported_issue TEXT NOT NULL,
    notes TEXT,
    custom_fields JSONB NOT NULL DEFAULT '{}'::jsonb,
    agreed_amount_minor BIGINT CHECK (agreed_amount_minor IS NULL OR agreed_amount_minor >= 0),
    currency_code CHAR(3) NOT NULL DEFAULT 'AED',
    version INTEGER NOT NULL DEFAULT 1,
    created_by UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_work_orders_status ON work_orders (status);
CREATE INDEX IF NOT EXISTS idx_work_orders_customer_id ON work_orders (customer_id);

CREATE TABLE IF NOT EXISTS quotations (
    id UUID PRIMARY KEY,
    work_order_id UUID NOT NULL REFERENCES work_orders(id),
    version INTEGER NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('DRAFT', 'SENT', 'APPROVED', 'REJECTED', 'SUPERSEDED', 'EXPIRED', 'CANCELLED')),
    total_minor BIGINT NOT NULL CHECK (total_minor >= 0),
    currency_code CHAR(3) NOT NULL,
    diagnosis TEXT NOT NULL,
    expires_at TIMESTAMPTZ,
    decision_source TEXT,
    decided_at TIMESTAMPTZ,
    created_by UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (work_order_id, version)
);

CREATE TABLE IF NOT EXISTS payments (
    id UUID PRIMARY KEY,
    work_order_id UUID NOT NULL REFERENCES work_orders(id),
    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    currency_code CHAR(3) NOT NULL,
    method TEXT NOT NULL CHECK (method IN ('CASH', 'CARD', 'BANK_TRANSFER', 'PAYMENT_LINK', 'OTHER')),
    reference TEXT,
    idempotency_key TEXT NOT NULL UNIQUE,
    recorded_by UUID NOT NULL,
    recorded_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- +goose Down
DROP TABLE IF EXISTS payments;
DROP TABLE IF EXISTS quotations;
DROP TABLE IF EXISTS work_orders;
DROP TABLE IF EXISTS service_categories;
DROP TABLE IF EXISTS customers;
DROP TABLE IF EXISTS reference_sequences;
