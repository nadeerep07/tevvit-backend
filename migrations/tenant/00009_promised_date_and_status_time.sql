-- +goose Up
-- The day staff promised the item would be ready, as a calendar day in the shop's timezone.
ALTER TABLE work_orders ADD COLUMN IF NOT EXISTS promised_on DATE;

-- When the order entered its current status. updated_at also moves for payments and edits, so it
-- cannot answer "how long has this been waiting for collection?".
ALTER TABLE work_orders ADD COLUMN IF NOT EXISTS status_changed_at TIMESTAMPTZ;
UPDATE work_orders SET status_changed_at = updated_at WHERE status_changed_at IS NULL;
ALTER TABLE work_orders ALTER COLUMN status_changed_at SET DEFAULT NOW();
ALTER TABLE work_orders ALTER COLUMN status_changed_at SET NOT NULL;

CREATE INDEX IF NOT EXISTS idx_payments_recorded_at ON payments (recorded_at);

-- +goose Down
DROP INDEX IF EXISTS idx_payments_recorded_at;
ALTER TABLE work_orders DROP COLUMN IF EXISTS status_changed_at;
ALTER TABLE work_orders DROP COLUMN IF EXISTS promised_on;
