-- +goose Up
-- When a session was first used. A refresh whose answer never reached the phone leaves a session
-- nobody has used; telling that apart from a stolen token avoids signing staff out.
ALTER TABLE platform.sessions ADD COLUMN IF NOT EXISTS first_used_at TIMESTAMPTZ;
UPDATE platform.sessions SET first_used_at = created_at WHERE first_used_at IS NULL;
CREATE INDEX IF NOT EXISTS sessions_token_family_idx ON platform.sessions (token_family_id);

-- +goose Down
DROP INDEX IF EXISTS platform.sessions_token_family_idx;
ALTER TABLE platform.sessions DROP COLUMN IF EXISTS first_used_at;
