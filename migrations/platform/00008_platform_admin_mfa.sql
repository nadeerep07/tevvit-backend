-- +goose Up
-- SEC-T401-01: TOTP two-step sign-in for HQ platform administrators.
-- Secrets are AES-256-GCM ciphertext (key MFA_ENCRYPTION_KEY, bound to user_id); recovery
-- codes are HMAC-SHA256 hashes. Neither is ever stored or logged in plaintext.
CREATE TABLE IF NOT EXISTS platform.user_mfa_totp (
    user_id UUID PRIMARY KEY REFERENCES platform.users(id) ON DELETE CASCADE,
    secret_ciphertext BYTEA NOT NULL,
    secret_nonce BYTEA NOT NULL,
    key_version SMALLINT NOT NULL DEFAULT 1,
    verified_at TIMESTAMPTZ,
    last_used_step BIGINT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS platform.user_mfa_recovery_codes (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES platform.users(id) ON DELETE CASCADE,
    code_hash TEXT NOT NULL,
    used_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, code_hash)
);

CREATE INDEX IF NOT EXISTS idx_user_mfa_recovery_codes_user_unused
    ON platform.user_mfa_recovery_codes (user_id) WHERE used_at IS NULL;

-- Superseded placeholder columns from 00004 (never written).
ALTER TABLE platform.platform_admins DROP COLUMN IF EXISTS mfa_secret_encrypted;

-- +goose Down
ALTER TABLE platform.platform_admins ADD COLUMN IF NOT EXISTS mfa_secret_encrypted TEXT;
DROP TABLE IF EXISTS platform.user_mfa_recovery_codes;
DROP TABLE IF EXISTS platform.user_mfa_totp;
