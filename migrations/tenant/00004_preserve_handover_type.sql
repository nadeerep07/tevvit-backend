-- +goose Up
ALTER TABLE handovers
    DROP CONSTRAINT handovers_handover_type_check;

ALTER TABLE handovers
    ADD CONSTRAINT handovers_handover_type_check
    CHECK (handover_type IN (
        'DELIVERED',
        'DELIVERED_REPAIRED',
        'RETURNED_UNREPAIRED',
        'RETURNED_REJECTED',
        'CANCELLED_RETURN'
    ));

-- +goose Down
ALTER TABLE handovers
    DROP CONSTRAINT handovers_handover_type_check;

ALTER TABLE handovers
    ADD CONSTRAINT handovers_handover_type_check
    CHECK (handover_type IN ('DELIVERED', 'RETURNED_UNREPAIRED', 'CANCELLED_RETURN'));

