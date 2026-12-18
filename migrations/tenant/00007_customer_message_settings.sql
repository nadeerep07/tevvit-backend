-- +goose Up
-- Customer WhatsApp messages: per-shop choice per event (AUTO / ASK / OFF) and a review step.
CREATE TABLE IF NOT EXISTS customer_message_settings (
    event_type TEXT PRIMARY KEY
        CHECK (event_type IN ('WORK_ORDER_RECEIVED', 'QUOTATION_READY', 'READY_FOR_COLLECTION', 'DELIVERED')),
    mode TEXT NOT NULL CHECK (mode IN ('AUTO', 'ASK', 'OFF')),
    extra_note TEXT NOT NULL DEFAULT '' CHECK (char_length(extra_note) <= 300),
    updated_by UUID,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Messages waiting for staff (AWAITING_REVIEW), skipped by staff (SKIPPED) or sent from the
-- staff member's own WhatsApp (SENT_MANUALLY). The worker only picks up PENDING rows.
ALTER TABLE notification_outbox DROP CONSTRAINT IF EXISTS notification_outbox_status_check;
ALTER TABLE notification_outbox ADD CONSTRAINT notification_outbox_status_check
    CHECK (status IN ('PENDING', 'PROCESSING', 'SENT', 'DELIVERED', 'FAILED', 'DEAD_LETTER',
                      'AWAITING_REVIEW', 'SKIPPED', 'SENT_MANUALLY'));
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS message_text TEXT;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS customer_name TEXT;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS reviewed_by UUID;
ALTER TABLE notification_outbox ADD COLUMN IF NOT EXISTS reviewed_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_notification_outbox_awaiting_review
    ON notification_outbox (created_at DESC) WHERE status = 'AWAITING_REVIEW';

-- +goose Down
DROP INDEX IF EXISTS idx_notification_outbox_awaiting_review;
UPDATE notification_outbox SET status = 'FAILED' WHERE status IN ('AWAITING_REVIEW', 'SKIPPED', 'SENT_MANUALLY');
ALTER TABLE notification_outbox DROP CONSTRAINT IF EXISTS notification_outbox_status_check;
ALTER TABLE notification_outbox ADD CONSTRAINT notification_outbox_status_check
    CHECK (status IN ('PENDING', 'PROCESSING', 'SENT', 'DELIVERED', 'FAILED', 'DEAD_LETTER'));
ALTER TABLE notification_outbox DROP COLUMN IF EXISTS reviewed_at;
ALTER TABLE notification_outbox DROP COLUMN IF EXISTS reviewed_by;
ALTER TABLE notification_outbox DROP COLUMN IF EXISTS customer_name;
ALTER TABLE notification_outbox DROP COLUMN IF EXISTS message_text;
DROP TABLE IF EXISTS customer_message_settings;
