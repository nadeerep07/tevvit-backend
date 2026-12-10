-- +goose Up
-- Tevvit Global Platform Schema (Initial Baseline — Wave 1 Scaffold)
-- Note: Pending formal ratification of ADR-0007 before production execution.

CREATE SCHEMA IF NOT EXISTS platform;

CREATE TABLE IF NOT EXISTS platform.organizations (
    id UUID PRIMARY KEY,
    slug TEXT NOT NULL UNIQUE,
    schema_name TEXT NOT NULL UNIQUE CHECK (schema_name ~ '^tenant_[a-f0-9]{8,16}$'),
    business_name TEXT NOT NULL,
    business_category TEXT NOT NULL DEFAULT 'electronics_appliance_repair',
    status TEXT NOT NULL DEFAULT 'PROVISIONING'
        CHECK (status IN ('PROVISIONING', 'ACTIVE', 'SUSPENDED', 'ARCHIVED')),
    provisioning_status TEXT NOT NULL DEFAULT 'PENDING'
        CHECK (provisioning_status IN ('PENDING', 'RUNNING', 'READY', 'FAILED')),
    schema_version INTEGER NOT NULL DEFAULT 0,
    country_code CHAR(2) NOT NULL DEFAULT 'AE',
    currency_code CHAR(3) NOT NULL DEFAULT 'AED',
    timezone TEXT NOT NULL DEFAULT 'Asia/Dubai',
    locale TEXT NOT NULL DEFAULT 'en',
    ref_prefix TEXT NOT NULL,
    ref_padding SMALLINT NOT NULL DEFAULT 6 CHECK (ref_padding BETWEEN 4 AND 10),
    ref_include_year BOOLEAN NOT NULL DEFAULT FALSE,
    primary_color CHAR(7) NOT NULL DEFAULT '#4F46E5' CHECK (primary_color ~ '^#[0-9A-Fa-f]{6}$'),
    secondary_color CHAR(7) NOT NULL DEFAULT '#818CF8' CHECK (secondary_color ~ '^#[0-9A-Fa-f]{6}$'),
    accent_color CHAR(7) CHECK (accent_color IS NULL OR accent_color ~ '^#[0-9A-Fa-f]{6}$'),
    logo_s3_key TEXT,
    branding_version INTEGER NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS platform.users (
    id UUID PRIMARY KEY,
    email TEXT NOT NULL UNIQUE,
    password_hash TEXT NOT NULL,
    full_name TEXT NOT NULL,
    phone_e164 TEXT,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    mfa_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS platform.organization_memberships (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES platform.users(id),
    organization_id UUID NOT NULL REFERENCES platform.organizations(id),
    role_key TEXT NOT NULL CHECK (role_key IN ('OWNER', 'MANAGER', 'RECEPTIONIST', 'TECHNICIAN')),
    status TEXT NOT NULL DEFAULT 'INVITED' CHECK (status IN ('INVITED', 'ACTIVE', 'DEACTIVATED')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, organization_id)
);

CREATE TABLE IF NOT EXISTS platform.sessions (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES platform.users(id),
    audience TEXT NOT NULL CHECK (audience IN ('shop', 'platform_admin')),
    active_organization_id UUID REFERENCES platform.organizations(id),
    token_family_id UUID NOT NULL,
    refresh_token_hash TEXT NOT NULL UNIQUE,
    rotated_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS platform.subscription_agreements (
    id UUID PRIMARY KEY,
    organization_id UUID NOT NULL REFERENCES platform.organizations(id),
    version INTEGER NOT NULL DEFAULT 1,
    status TEXT NOT NULL CHECK (status IN ('TRIAL', 'ACTIVE', 'PAYMENT_DUE', 'GRACE_PERIOD', 'EXPIRED', 'SUSPENDED', 'CANCELLED')),
    recurring_price_minor BIGINT NOT NULL CHECK (recurring_price_minor >= 0),
    setup_fee_minor BIGINT NOT NULL DEFAULT 0 CHECK (setup_fee_minor >= 0),
    currency_code CHAR(3) NOT NULL,
    billing_interval TEXT NOT NULL CHECK (billing_interval IN ('MONTHLY', 'QUARTERLY', 'ANNUAL')),
    max_staff_users INTEGER NOT NULL DEFAULT 10,
    max_branches INTEGER NOT NULL DEFAULT 1,
    max_storage_mb INTEGER NOT NULL DEFAULT 2048,
    max_whatsapp_messages_monthly INTEGER NOT NULL DEFAULT 0,
    effective_from TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    current_period_end TIMESTAMPTZ,
    internal_notes TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (organization_id, version)
);

CREATE TABLE IF NOT EXISTS platform.mobile_app_versions (
    id UUID PRIMARY KEY,
    platform TEXT NOT NULL CHECK (platform IN ('android', 'ios')),
    latest_version TEXT NOT NULL,
    minimum_supported_version TEXT NOT NULL,
    recommended_update BOOLEAN NOT NULL DEFAULT FALSE,
    force_update BOOLEAN NOT NULL DEFAULT FALSE,
    maintenance_mode BOOLEAN NOT NULL DEFAULT FALSE,
    update_message TEXT NOT NULL DEFAULT '',
    store_url TEXT NOT NULL,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- +goose Down
DROP TABLE IF EXISTS platform.mobile_app_versions;
DROP TABLE IF EXISTS platform.subscription_agreements;
DROP TABLE IF EXISTS platform.sessions;
DROP TABLE IF EXISTS platform.organization_memberships;
DROP TABLE IF EXISTS platform.users;
DROP TABLE IF EXISTS platform.organizations;
