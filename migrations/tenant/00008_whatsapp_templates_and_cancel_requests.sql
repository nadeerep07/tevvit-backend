-- +goose Up
-- Wording a shop picks for each automatic WhatsApp update (Meta-approved templates).
ALTER TABLE customer_message_settings
    ADD COLUMN IF NOT EXISTS template_style TEXT NOT NULL DEFAULT 'en'
        CHECK (template_style IN ('en', 'en_short', 'ar'));

-- A customer tapped "Cancel booking" on WhatsApp. Staff decide: cancel the order or keep it.
CREATE TABLE IF NOT EXISTS work_order_cancel_requests (
    work_order_id UUID PRIMARY KEY REFERENCES work_orders(id) ON DELETE CASCADE,
    requested_at TIMESTAMPTZ NOT NULL,
    source TEXT NOT NULL DEFAULT 'WHATSAPP' CHECK (source IN ('WHATSAPP')),
    provider_message_id TEXT,
    resolved_at TIMESTAMPTZ,
    resolved_by UUID,
    resolution TEXT CHECK (resolution IN ('CANCELLED', 'KEPT'))
);
CREATE INDEX IF NOT EXISTS idx_work_order_cancel_requests_open
    ON work_order_cancel_requests (requested_at DESC) WHERE resolved_at IS NULL;

-- +goose Down
DROP TABLE IF EXISTS work_order_cancel_requests;
ALTER TABLE customer_message_settings DROP COLUMN IF EXISTS template_style;
