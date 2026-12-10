-- +goose Up
-- Super Admin Product Tour Progress (isolated within global platform schema boundary)

CREATE TABLE IF NOT EXISTS platform.admin_product_tour_progress (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL REFERENCES platform.users(id),
    app_id TEXT NOT NULL DEFAULT 'super_admin' CHECK (app_id = 'super_admin'),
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

-- +goose Down
DROP TABLE IF EXISTS platform.admin_product_tour_progress;
