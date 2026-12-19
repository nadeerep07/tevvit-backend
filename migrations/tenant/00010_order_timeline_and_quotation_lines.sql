-- +goose Up
-- The order's history. It used to live only in the API's memory, so every restart lost it.
CREATE TABLE IF NOT EXISTS work_order_history (
    id UUID PRIMARY KEY,
    work_order_id UUID NOT NULL REFERENCES work_orders(id) ON DELETE CASCADE,
    seq BIGINT GENERATED ALWAYS AS IDENTITY,
    from_status TEXT,
    to_status TEXT NOT NULL,
    action TEXT NOT NULL DEFAULT '',
    actor_user_id UUID,
    actor_type TEXT NOT NULL DEFAULT 'STAFF',
    reason TEXT NOT NULL DEFAULT '',
    notes TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_work_order_history_order ON work_order_history (work_order_id, created_at, seq);

-- Rebuild what can be known for sure for orders that already exist.
INSERT INTO work_order_history (id, work_order_id, from_status, to_status, action, actor_user_id, actor_type, reason, created_at)
SELECT gen_random_uuid(), e.work_order_id, NULL, e.to_status, e.action, e.actor_user_id, e.actor_type, '', e.at
FROM (
    SELECT w.id AS work_order_id, 'RECEIVED' AS to_status, '' AS action, w.created_by AS actor_user_id, 'STAFF' AS actor_type, w.created_at AS at, 1 AS pos
    FROM work_orders w
    UNION ALL
    SELECT q.work_order_id, 'AWAITING_CUSTOMER_APPROVAL', 'issue_quotation', q.created_by, 'STAFF', q.created_at, 2
    FROM quotations q WHERE q.decided_at IS NULL OR q.decided_at > q.created_at
    UNION ALL
    SELECT q.work_order_id, CASE WHEN q.status = 'REJECTED' THEN 'CUSTOMER_REJECTED' ELSE 'APPROVED_WAITING_FOR_SERVICE' END,
        CASE WHEN q.status = 'REJECTED' THEN 'reject_quotation' ELSE 'approve_quotation' END,
        q.decided_by,
        CASE WHEN q.decision_source LIKE 'WHATSAPP%' THEN 'CUSTOMER_WHATSAPP' WHEN q.decision_source = 'CUSTOMER_PORTAL' THEN 'CUSTOMER_PORTAL' ELSE 'STAFF' END,
        q.decided_at, 3
    FROM quotations q WHERE q.decided_at IS NOT NULL AND q.status IN ('APPROVED', 'REJECTED', 'SUPERSEDED')
    UNION ALL
    SELECT w.id, w.status, '', NULL, 'SYSTEM', w.status_changed_at, 4
    FROM work_orders w
    WHERE w.status NOT IN ('RECEIVED', 'AWAITING_CUSTOMER_APPROVAL', 'APPROVED_WAITING_FOR_SERVICE', 'CUSTOMER_REJECTED')
) e
WHERE NOT EXISTS (SELECT 1 FROM work_order_history h WHERE h.work_order_id = e.work_order_id)
ORDER BY e.work_order_id, e.at, e.pos;

-- What the customer is paying for. Only the total was stored before.
ALTER TABLE quotations ADD COLUMN IF NOT EXISTS line_items JSONB NOT NULL DEFAULT '[]'::jsonb;

UPDATE quotations SET line_items = CASE
    WHEN service_charge_minor + parts_charge_minor > 0 THEN
        (CASE WHEN service_charge_minor > 0 THEN jsonb_build_array(jsonb_build_object('id', gen_random_uuid(), 'description', 'Service', 'quantity', 1, 'unit_price_minor', service_charge_minor, 'line_total_minor', service_charge_minor)) ELSE '[]'::jsonb END)
        || (CASE WHEN parts_charge_minor > 0 THEN jsonb_build_array(jsonb_build_object('id', gen_random_uuid(), 'description', 'Parts', 'quantity', 1, 'unit_price_minor', parts_charge_minor, 'line_total_minor', parts_charge_minor)) ELSE '[]'::jsonb END)
    ELSE jsonb_build_array(jsonb_build_object('id', gen_random_uuid(), 'description', 'Service and parts', 'quantity', 1, 'unit_price_minor', total_minor - tax_minor + discount_minor, 'line_total_minor', total_minor - tax_minor + discount_minor))
END
WHERE line_items = '[]'::jsonb AND total_minor - tax_minor + discount_minor > 0;

-- Only one approved price counts: the newest.
UPDATE quotations q SET status = 'SUPERSEDED'
WHERE q.status = 'APPROVED'
  AND EXISTS (SELECT 1 FROM quotations n WHERE n.work_order_id = q.work_order_id AND n.status = 'APPROVED' AND n.version > q.version);

-- +goose Down
ALTER TABLE quotations DROP COLUMN IF EXISTS line_items;
DROP TABLE IF EXISTS work_order_history;
