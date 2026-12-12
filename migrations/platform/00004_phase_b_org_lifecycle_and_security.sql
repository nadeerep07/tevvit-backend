-- +goose Up
-- Phase B Batch 1: Organization lifecycle, password security, DB-backed platform admins, and platform audit logs.
-- Expand-only and idempotent (IF NOT EXISTS).

ALTER TABLE platform.organizations
    ADD COLUMN IF NOT EXISTS suspended_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS suspended_reason TEXT,
    ADD COLUMN IF NOT EXISTS archived_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS trade_name TEXT,
    ADD COLUMN IF NOT EXISTS contact_phone TEXT,
    ADD COLUMN IF NOT EXISTS contact_email TEXT,
    ADD COLUMN IF NOT EXISTS logo_url TEXT;

ALTER TABLE platform.users
    ADD COLUMN IF NOT EXISTS must_change_password BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS password_changed_at TIMESTAMPTZ;

ALTER TABLE platform.organization_memberships
    DROP CONSTRAINT IF EXISTS organization_memberships_status_check;

ALTER TABLE platform.organization_memberships
    ADD CONSTRAINT organization_memberships_status_check
    CHECK (status IN ('INVITED', 'ACTIVE', 'DEACTIVATED', 'INACTIVE'));

CREATE TABLE IF NOT EXISTS platform.platform_admins (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL UNIQUE REFERENCES platform.users(id),
    admin_role TEXT NOT NULL DEFAULT 'super_admin',
    mfa_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    mfa_secret_encrypted TEXT,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS platform.audit_logs (
    id UUID PRIMARY KEY,
    actor_user_id UUID,
    actor_email TEXT,
    actor_audience TEXT,
    action TEXT NOT NULL,
    target_organization_id UUID,
    target_resource_type TEXT,
    target_resource_id TEXT,
    reason TEXT,
    before_json JSONB,
    after_json JSONB,
    request_id TEXT,
    result TEXT NOT NULL DEFAULT 'SUCCESS',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_platform_audit_logs_org_created
    ON platform.audit_logs (target_organization_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_platform_audit_logs_created
    ON platform.audit_logs (created_at DESC);

CREATE INDEX IF NOT EXISTS idx_platform_sessions_active_org
    ON platform.sessions (active_organization_id)
    WHERE revoked_at IS NULL;

-- +goose Down
DROP INDEX IF EXISTS platform.idx_platform_sessions_active_org;
DROP INDEX IF EXISTS platform.idx_platform_audit_logs_created;
DROP INDEX IF EXISTS platform.idx_platform_audit_logs_org_created;
DROP TABLE IF EXISTS platform.audit_logs;
DROP TABLE IF EXISTS platform.platform_admins;

ALTER TABLE platform.users
    DROP COLUMN IF EXISTS password_changed_at,
    DROP COLUMN IF EXISTS must_change_password;

ALTER TABLE platform.organizations
    DROP COLUMN IF EXISTS logo_url,
    DROP COLUMN IF EXISTS contact_email,
    DROP COLUMN IF EXISTS contact_phone,
    DROP COLUMN IF EXISTS trade_name,
    DROP COLUMN IF EXISTS archived_at,
    DROP COLUMN IF EXISTS suspended_reason,
    DROP COLUMN IF EXISTS suspended_at;
