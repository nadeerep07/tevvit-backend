-- +goose Up
-- Browsers and home screen apps where a staff member turned on phone alerts. One row per device.
CREATE TABLE IF NOT EXISTS platform.push_subscriptions (
    id UUID PRIMARY KEY,
    endpoint_hash TEXT NOT NULL UNIQUE,
    endpoint TEXT NOT NULL,
    p256dh TEXT NOT NULL,
    auth TEXT NOT NULL,
    user_id UUID NOT NULL REFERENCES platform.users(id) ON DELETE CASCADE,
    organization_id UUID NOT NULL REFERENCES platform.organizations(id) ON DELETE CASCADE,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_push_subscriptions_org ON platform.push_subscriptions (organization_id, user_id);

-- +goose Down
DROP TABLE IF EXISTS platform.push_subscriptions;
