-- +goose Up
-- Remembers requests that were already carried out, so repeating one after a lost connection or a
-- server restart returns the first result instead of creating a second order, price or handover.
CREATE TABLE IF NOT EXISTS request_keys (
    scope TEXT NOT NULL,
    key_hash TEXT NOT NULL,
    result_id UUID NOT NULL,
    result JSONB,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (scope, key_hash)
);

-- +goose Down
DROP TABLE IF EXISTS request_keys;
