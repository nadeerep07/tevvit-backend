-- +goose Up
ALTER TABLE inspections
    ADD COLUMN IF NOT EXISTS reason TEXT;

-- +goose Down
ALTER TABLE inspections
    DROP COLUMN IF EXISTS reason;
