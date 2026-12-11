-- +goose Up
-- Platform migration tracking and automated tenant provisioning run ledger (Task T-201).
-- Expand-only, idempotent DDL.

CREATE TABLE IF NOT EXISTS platform.schema_migrations (
    version INTEGER PRIMARY KEY,
    name TEXT NOT NULL,
    applied_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS platform.tenant_provisioning_runs (
    id UUID PRIMARY KEY,
    organization_id UUID NOT NULL REFERENCES platform.organizations(id),
    schema_name TEXT NOT NULL CHECK (schema_name ~ '^tenant_[a-f0-9]{8,16}$'),
    status TEXT NOT NULL CHECK (status IN ('PENDING', 'RUNNING', 'COMPLETED', 'FAILED')),
    target_version INTEGER NOT NULL DEFAULT 0 CHECK (target_version >= 0),
    applied_version INTEGER NOT NULL DEFAULT 0 CHECK (applied_version >= 0),
    error_message TEXT,
    started_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_tenant_provisioning_runs_org_created
    ON platform.tenant_provisioning_runs (organization_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_tenant_provisioning_runs_status
    ON platform.tenant_provisioning_runs (status);

-- +goose Down
DROP TABLE IF EXISTS platform.tenant_provisioning_runs;
DROP TABLE IF EXISTS platform.schema_migrations;
