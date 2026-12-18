-- +goose Up
ALTER TABLE notification_outbox
    ADD COLUMN IF NOT EXISTS provider_message_id TEXT
        GENERATED ALWAYS AS (NULLIF(payload_json ->> 'provider_message_id', '')) STORED,
    ADD COLUMN IF NOT EXISTS delivery_status TEXT
        CHECK (delivery_status IN ('SENT', 'DELIVERED', 'READ', 'FAILED')),
    ADD COLUMN IF NOT EXISTS delivery_updated_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_notification_outbox_provider_message_id
    ON notification_outbox (provider_message_id)
    WHERE provider_message_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS idx_notification_outbox_provider_message_id;
ALTER TABLE notification_outbox
    DROP COLUMN IF EXISTS delivery_updated_at,
    DROP COLUMN IF EXISTS delivery_status,
    DROP COLUMN IF EXISTS provider_message_id;
