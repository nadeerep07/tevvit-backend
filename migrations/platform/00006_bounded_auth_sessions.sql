-- +goose Up
ALTER TABLE platform.sessions
    ADD COLUMN policy_key TEXT,
    ADD COLUMN absolute_expires_at TIMESTAMPTZ,
    ADD COLUMN last_activity_at TIMESTAMPTZ;

-- Existing refresh rows may live for seven rolling days. Clamp every legacy session
-- to a deadline derived from its original creation time, and start its idle window at
-- migration time because no trustworthy historical activity timestamp exists.
UPDATE platform.sessions
SET policy_key = CASE
        WHEN audience = 'platform_admin' THEN 'hq'
        -- Historical rows do not identify the app. Apply the stricter shop policy.
        ELSE 'owner_admin'
    END,
    absolute_expires_at = LEAST(
        expires_at,
        created_at + CASE WHEN audience = 'platform_admin'
            THEN INTERVAL '4 hours'
            ELSE INTERVAL '8 hours'
        END
    ),
    last_activity_at = NOW();

ALTER TABLE platform.sessions
    ALTER COLUMN policy_key SET NOT NULL,
    ALTER COLUMN absolute_expires_at SET NOT NULL,
    ALTER COLUMN last_activity_at SET NOT NULL,
    ALTER COLUMN last_activity_at SET DEFAULT NOW(),
    ADD CONSTRAINT sessions_policy_key_check CHECK (policy_key IN ('hq', 'owner_admin', 'workspace', 'mobile')),
    ADD CONSTRAINT sessions_absolute_expiry_check CHECK (absolute_expires_at >= created_at);

CREATE INDEX IF NOT EXISTS sessions_active_expiry_idx
    ON platform.sessions (absolute_expires_at, last_activity_at)
    WHERE revoked_at IS NULL AND rotated_at IS NULL;

-- +goose Down
DROP INDEX IF EXISTS platform.sessions_active_expiry_idx;
ALTER TABLE platform.sessions
    DROP CONSTRAINT IF EXISTS sessions_absolute_expiry_check,
    DROP CONSTRAINT IF EXISTS sessions_policy_key_check,
    DROP COLUMN IF EXISTS last_activity_at,
    DROP COLUMN IF EXISTS absolute_expires_at,
    DROP COLUMN IF EXISTS policy_key;
