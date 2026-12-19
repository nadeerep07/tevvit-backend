-- +goose Up
-- "Keep me signed in on this phone": a longer session for a staff member's own device.
ALTER TABLE platform.sessions DROP CONSTRAINT IF EXISTS sessions_policy_key_check;
ALTER TABLE platform.sessions ADD CONSTRAINT sessions_policy_key_check
    CHECK (policy_key IN ('hq', 'owner_admin', 'workspace', 'workspace_device', 'mobile'));

-- +goose Down
-- Older releases do not know this policy: those staff sign in again.
DELETE FROM platform.sessions WHERE policy_key = 'workspace_device';
ALTER TABLE platform.sessions DROP CONSTRAINT IF EXISTS sessions_policy_key_check;
ALTER TABLE platform.sessions ADD CONSTRAINT sessions_policy_key_check
    CHECK (policy_key IN ('hq', 'owner_admin', 'workspace', 'mobile'));
