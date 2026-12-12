-- +goose Up
-- Phase C Batch 1: Server-side single-use password reset tokens with audience separation and superseding.
-- Expand-only and idempotent (IF NOT EXISTS).

CREATE TABLE IF NOT EXISTS platform.password_reset_tokens (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES platform.users(id),
    audience TEXT NOT NULL CHECK (audience IN ('shop', 'platform_admin')),
    token_hash TEXT NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    consumed_at TIMESTAMPTZ,
    superseded_at TIMESTAMPTZ,
    requested_ip TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_password_reset_tokens_user_audience
    ON platform.password_reset_tokens (user_id, audience);

CREATE INDEX IF NOT EXISTS idx_password_reset_tokens_expires_at
    ON platform.password_reset_tokens (expires_at);

-- +goose Down
DROP INDEX IF EXISTS platform.idx_password_reset_tokens_expires_at;
DROP INDEX IF EXISTS platform.idx_password_reset_tokens_user_audience;
DROP TABLE IF EXISTS platform.password_reset_tokens;
