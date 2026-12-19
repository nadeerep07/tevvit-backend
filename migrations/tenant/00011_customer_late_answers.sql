-- +goose Up
-- A customer answered a price and later tapped the other answer. The first answer stands; staff call.
CREATE TABLE IF NOT EXISTS work_order_late_answers (
    work_order_id UUID PRIMARY KEY REFERENCES work_orders(id) ON DELETE CASCADE,
    quotation_id UUID NOT NULL REFERENCES quotations(id) ON DELETE CASCADE,
    answer TEXT NOT NULL CHECK (answer IN ('APPROVED', 'REJECTED')),
    source_key TEXT NOT NULL DEFAULT '',
    answered_at TIMESTAMPTZ NOT NULL,
    resolved_at TIMESTAMPTZ,
    resolved_by UUID
);

-- +goose Down
DROP TABLE IF EXISTS work_order_late_answers;
