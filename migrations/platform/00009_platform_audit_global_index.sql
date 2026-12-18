-- +goose Up
-- HQ global audit log: newest-first keyset pagination and the common filters.
CREATE INDEX IF NOT EXISTS idx_platform_audit_logs_created_id
    ON platform.audit_logs (created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_platform_audit_logs_action_created
    ON platform.audit_logs (action, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_platform_audit_logs_resource
    ON platform.audit_logs (target_resource_id) WHERE target_resource_id IS NOT NULL;

-- +goose Down
DROP INDEX IF EXISTS platform.idx_platform_audit_logs_resource;
DROP INDEX IF EXISTS platform.idx_platform_audit_logs_action_created;
DROP INDEX IF EXISTS platform.idx_platform_audit_logs_created_id;
