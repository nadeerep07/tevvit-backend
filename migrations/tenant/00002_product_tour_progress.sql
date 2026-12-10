-- +goose Up
-- Per-tenant Product Tour Progress (executed inside SET LOCAL search_path TO tenant_<hex>, pg_catalog)
-- Strictly isolated per tenant schema; users may only read/update their own progress.

CREATE TABLE IF NOT EXISTS product_tour_progress (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL,
    app_id TEXT NOT NULL CHECK (app_id IN ('shop_web', 'owner_admin', 'mobile')),
    tour_id TEXT NOT NULL,
    tour_version INTEGER NOT NULL CHECK (tour_version >= 1),
    status TEXT NOT NULL CHECK (status IN ('NOT_STARTED', 'IN_PROGRESS', 'COMPLETED', 'SKIPPED')),
    last_completed_step_id TEXT,
    started_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    skipped_at TIMESTAMPTZ,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (user_id, app_id, tour_id, tour_version)
);

CREATE INDEX IF NOT EXISTS idx_product_tour_progress_user_app
    ON product_tour_progress (user_id, app_id);

-- +goose Down
DROP TABLE IF EXISTS product_tour_progress;
