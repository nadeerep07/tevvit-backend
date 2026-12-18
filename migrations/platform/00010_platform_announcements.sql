-- +goose Up
-- HQ announcements: notices shown as a banner in Workspace and Business, to all shops or one shop.
CREATE TABLE IF NOT EXISTS platform.announcements (
    id UUID PRIMARY KEY,
    title TEXT NOT NULL CHECK (char_length(title) BETWEEN 1 AND 120),
    body TEXT NOT NULL DEFAULT '' CHECK (char_length(body) <= 1000),
    severity TEXT NOT NULL DEFAULT 'INFO' CHECK (severity IN ('INFO', 'WARNING', 'CRITICAL')),
    organization_id UUID REFERENCES platform.organizations(id) ON DELETE CASCADE,
    starts_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ends_at TIMESTAMPTZ,
    created_by UUID REFERENCES platform.users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    ended_at TIMESTAMPTZ,
    ended_by UUID REFERENCES platform.users(id),
    CHECK (ends_at IS NULL OR ends_at > starts_at)
);

CREATE INDEX IF NOT EXISTS idx_platform_announcements_live
    ON platform.announcements (starts_at DESC)
    WHERE ended_at IS NULL;

-- +goose Down
DROP TABLE IF EXISTS platform.announcements;
