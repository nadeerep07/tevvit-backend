-- +goose Up
-- Phase D: append-only Tevvit SaaS invoices and manually confirmed external payments.
-- Platform-only data: never place tenant customer collections in these tables.

ALTER TABLE platform.subscription_agreements
    ADD COLUMN IF NOT EXISTS plan_name TEXT NOT NULL DEFAULT 'Custom Agreement',
    ADD COLUMN IF NOT EXISTS enabled_modules JSONB NOT NULL DEFAULT '[]'::jsonb,
    ADD COLUMN IF NOT EXISTS feature_flags JSONB NOT NULL DEFAULT '{}'::jsonb,
    ADD COLUMN IF NOT EXISTS grace_period_days INTEGER NOT NULL DEFAULT 7 CHECK (grace_period_days BETWEEN 0 AND 90),
    ADD COLUMN IF NOT EXISTS custom_terms TEXT,
    ADD COLUMN IF NOT EXISTS created_by UUID REFERENCES platform.users(id),
    ADD COLUMN IF NOT EXISTS idempotency_key TEXT;

CREATE UNIQUE INDEX IF NOT EXISTS idx_subscription_agreements_idempotency
    ON platform.subscription_agreements (idempotency_key)
    WHERE idempotency_key IS NOT NULL;

CREATE TABLE IF NOT EXISTS platform.billing_issuer_profiles (
    id UUID PRIMARY KEY,
    trading_name TEXT NOT NULL DEFAULT 'Tevvit',
    legal_provider_name TEXT,
    business_address TEXT,
    contact_email TEXT,
    contact_phone TEXT,
    registration_id TEXT,
    tax_registration_id TEXT,
    tax_treatment TEXT NOT NULL DEFAULT 'NONE',
    is_test_mode BOOLEAN NOT NULL DEFAULT TRUE,
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    updated_by UUID REFERENCES platform.users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_billing_issuer_profiles_single_active
    ON platform.billing_issuer_profiles ((is_active)) WHERE is_active = TRUE;

CREATE TABLE IF NOT EXISTS platform.payment_instruction_methods (
    id UUID PRIMARY KEY,
    organization_id UUID REFERENCES platform.organizations(id),
    method_name TEXT NOT NULL,
    beneficiary_name TEXT NOT NULL,
    bank_name TEXT NOT NULL DEFAULT '',
    account_details TEXT NOT NULL,
    swift_bic TEXT NOT NULL DEFAULT '',
    supported_currencies CHAR(3)[] NOT NULL,
    reference_instructions TEXT NOT NULL DEFAULT '',
    additional_guidance TEXT NOT NULL DEFAULT '',
    is_active BOOLEAN NOT NULL DEFAULT TRUE,
    created_by UUID REFERENCES platform.users(id),
    updated_by UUID REFERENCES platform.users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (cardinality(supported_currencies) > 0),
    CHECK (method_name <> '' AND beneficiary_name <> '' AND account_details <> '')
);

CREATE INDEX IF NOT EXISTS idx_payment_instruction_methods_org_active
    ON platform.payment_instruction_methods (organization_id, is_active);

CREATE TABLE IF NOT EXISTS platform.saas_invoice_sequences (
    invoice_year INTEGER PRIMARY KEY,
    last_value BIGINT NOT NULL CHECK (last_value >= 0)
);

CREATE TABLE IF NOT EXISTS platform.saas_invoices (
    id UUID PRIMARY KEY,
    invoice_number TEXT NOT NULL UNIQUE,
    organization_id UUID NOT NULL REFERENCES platform.organizations(id),
    subscription_agreement_id UUID REFERENCES platform.subscription_agreements(id),
    agreement_version INTEGER,
    invoice_type TEXT NOT NULL CHECK (invoice_type IN ('RECURRING', 'SETUP_FEE', 'MANUAL')),
    currency CHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    subtotal_minor BIGINT NOT NULL CHECK (subtotal_minor >= 0),
    discount_minor BIGINT NOT NULL DEFAULT 0 CHECK (discount_minor >= 0),
    tax_minor BIGINT NOT NULL DEFAULT 0 CHECK (tax_minor >= 0),
    total_minor BIGINT NOT NULL CHECK (total_minor >= 0),
    paid_minor BIGINT NOT NULL DEFAULT 0 CHECK (paid_minor >= 0),
    credited_minor BIGINT NOT NULL DEFAULT 0 CHECK (credited_minor >= 0),
    balance_due_minor BIGINT NOT NULL CHECK (balance_due_minor >= 0),
    status TEXT NOT NULL CHECK (status IN ('DRAFT', 'ISSUED', 'PARTIALLY_PAID', 'PAID', 'CREDITED', 'OVERDUE', 'VOID')),
    issued_at TIMESTAMPTZ,
    due_at TIMESTAMPTZ,
    service_period_start TIMESTAMPTZ,
    service_period_end TIMESTAMPTZ,
    issuer_snapshot_json JSONB NOT NULL,
    notes TEXT NOT NULL DEFAULT '',
    idempotency_key TEXT NOT NULL UNIQUE,
    created_by UUID REFERENCES platform.users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (discount_minor <= subtotal_minor),
    CHECK (total_minor = subtotal_minor - discount_minor + tax_minor),
    CHECK (paid_minor <= total_minor AND credited_minor <= total_minor - paid_minor),
    CHECK (balance_due_minor = total_minor - paid_minor - credited_minor),
    CHECK ((service_period_start IS NULL) = (service_period_end IS NULL)),
    CHECK (service_period_end IS NULL OR service_period_end > service_period_start)
);

CREATE INDEX IF NOT EXISTS idx_saas_invoices_org_created
    ON platform.saas_invoices (organization_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_saas_invoices_status_due
    ON platform.saas_invoices (status, due_at) WHERE status IN ('ISSUED', 'PARTIALLY_PAID', 'OVERDUE');
CREATE UNIQUE INDEX IF NOT EXISTS idx_saas_invoices_recurring_period
    ON platform.saas_invoices (subscription_agreement_id, service_period_start, service_period_end)
    WHERE invoice_type = 'RECURRING';
CREATE UNIQUE INDEX IF NOT EXISTS idx_saas_invoices_single_setup_fee_per_agreement
    ON platform.saas_invoices (subscription_agreement_id)
    WHERE invoice_type = 'SETUP_FEE' AND subscription_agreement_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS platform.saas_invoice_line_items (
    id UUID PRIMARY KEY,
    invoice_id UUID NOT NULL REFERENCES platform.saas_invoices(id),
    description TEXT NOT NULL CHECK (description <> ''),
    quantity BIGINT NOT NULL CHECK (quantity > 0),
    unit_price_minor BIGINT NOT NULL CHECK (unit_price_minor >= 0),
    line_total_minor BIGINT NOT NULL CHECK (line_total_minor >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (quantity <= 9223372036854775807 / GREATEST(unit_price_minor, 1)),
    CHECK (line_total_minor = quantity * unit_price_minor)
);

CREATE INDEX IF NOT EXISTS idx_saas_invoice_line_items_invoice
    ON platform.saas_invoice_line_items (invoice_id);

CREATE TABLE IF NOT EXISTS platform.saas_invoice_events (
    id UUID PRIMARY KEY,
    invoice_id UUID NOT NULL REFERENCES platform.saas_invoices(id),
    event_type TEXT NOT NULL CHECK (event_type IN ('DRAFT_CREATED', 'ISSUED', 'PAYMENT_CONFIRMED', 'CREDIT_NOTE_CREATED', 'OVERDUE', 'VOIDED')),
    actor_user_id UUID REFERENCES platform.users(id),
    reason TEXT NOT NULL DEFAULT '',
    event_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_saas_invoice_events_invoice_created
    ON platform.saas_invoice_events (invoice_id, created_at DESC);

CREATE TABLE IF NOT EXISTS platform.saas_payment_submissions (
    id UUID PRIMARY KEY,
    organization_id UUID NOT NULL REFERENCES platform.organizations(id),
    invoice_id UUID NOT NULL REFERENCES platform.saas_invoices(id),
    reported_amount_minor BIGINT NOT NULL CHECK (reported_amount_minor > 0),
    reported_currency CHAR(3) NOT NULL CHECK (reported_currency ~ '^[A-Z]{3}$'),
    payment_method_name TEXT NOT NULL,
    transaction_reference TEXT NOT NULL CHECK (transaction_reference <> ''),
    payment_date TIMESTAMPTZ NOT NULL,
    notes TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('PENDING_VERIFICATION', 'VERIFIED', 'REJECTED', 'CANCELLED')),
    submitted_by_user_id UUID NOT NULL REFERENCES platform.users(id),
    reviewed_by_user_id UUID REFERENCES platform.users(id),
    reviewed_at TIMESTAMPTZ,
    rejection_reason TEXT,
    idempotency_key TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_saas_payment_submissions_org_reference
    ON platform.saas_payment_submissions (organization_id, transaction_reference)
    WHERE status IN ('PENDING_VERIFICATION', 'VERIFIED');
CREATE INDEX IF NOT EXISTS idx_saas_payment_submissions_pending
    ON platform.saas_payment_submissions (created_at) WHERE status = 'PENDING_VERIFICATION';

CREATE TABLE IF NOT EXISTS platform.saas_confirmed_payments (
    id UUID PRIMARY KEY,
    organization_id UUID NOT NULL REFERENCES platform.organizations(id),
    invoice_id UUID NOT NULL REFERENCES platform.saas_invoices(id),
    submission_id UUID UNIQUE REFERENCES platform.saas_payment_submissions(id),
    invoice_currency CHAR(3) NOT NULL CHECK (invoice_currency ~ '^[A-Z]{3}$'),
    allocated_invoice_amount_minor BIGINT NOT NULL CHECK (allocated_invoice_amount_minor > 0),
    original_payment_currency CHAR(3) NOT NULL CHECK (original_payment_currency ~ '^[A-Z]{3}$'),
    original_payment_amount_minor BIGINT NOT NULL CHECK (original_payment_amount_minor > 0),
    settlement_currency CHAR(3) NOT NULL CHECK (settlement_currency ~ '^[A-Z]{3}$'),
    settlement_amount_minor BIGINT NOT NULL CHECK (settlement_amount_minor > 0),
    exchange_rate_display TEXT NOT NULL DEFAULT '',
    bank_fee_minor BIGINT NOT NULL DEFAULT 0 CHECK (bank_fee_minor >= 0),
    exchange_difference_minor BIGINT NOT NULL DEFAULT 0,
    provider TEXT NOT NULL DEFAULT 'manual_external' CHECK (provider = 'manual_external'),
    payment_method_name TEXT NOT NULL,
    transaction_reference TEXT NOT NULL,
    receipt_number TEXT NOT NULL UNIQUE,
    verified_by_user_id UUID NOT NULL REFERENCES platform.users(id),
    verified_at TIMESTAMPTZ NOT NULL,
    idempotency_key TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK ((invoice_currency = original_payment_currency AND invoice_currency = settlement_currency)
        OR (exchange_rate_display ~ '^[0-9]+(\.[0-9]+)?$' AND exchange_rate_display !~ '^0+(\.0+)?$'))
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_saas_confirmed_payments_org_reference
    ON platform.saas_confirmed_payments (organization_id, transaction_reference);
CREATE INDEX IF NOT EXISTS idx_saas_confirmed_payments_invoice
    ON platform.saas_confirmed_payments (invoice_id, verified_at DESC);

CREATE TABLE IF NOT EXISTS platform.saas_receipt_sequences (
    receipt_year INTEGER PRIMARY KEY,
    last_value BIGINT NOT NULL CHECK (last_value >= 0)
);

CREATE TABLE IF NOT EXISTS platform.saas_payment_allocations (
    id UUID PRIMARY KEY,
    payment_id UUID NOT NULL REFERENCES platform.saas_confirmed_payments(id),
    invoice_id UUID NOT NULL REFERENCES platform.saas_invoices(id),
    invoice_currency CHAR(3) NOT NULL CHECK (invoice_currency ~ '^[A-Z]{3}$'),
    allocated_invoice_amount_minor BIGINT NOT NULL CHECK (allocated_invoice_amount_minor > 0),
    original_payment_currency CHAR(3) NOT NULL CHECK (original_payment_currency ~ '^[A-Z]{3}$'),
    original_payment_amount_minor BIGINT NOT NULL CHECK (original_payment_amount_minor > 0),
    settlement_currency CHAR(3) NOT NULL CHECK (settlement_currency ~ '^[A-Z]{3}$'),
    settlement_amount_minor BIGINT NOT NULL CHECK (settlement_amount_minor > 0),
    exchange_rate_display TEXT NOT NULL DEFAULT '',
    bank_fee_minor BIGINT NOT NULL DEFAULT 0 CHECK (bank_fee_minor >= 0),
    exchange_difference_minor BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK ((invoice_currency = original_payment_currency AND invoice_currency = settlement_currency)
        OR (exchange_rate_display ~ '^[0-9]+(\.[0-9]+)?$' AND exchange_rate_display !~ '^0+(\.0+)?$'))
);

CREATE TABLE IF NOT EXISTS platform.saas_credit_note_sequences (
    credit_year INTEGER PRIMARY KEY,
    last_value BIGINT NOT NULL CHECK (last_value >= 0)
);

CREATE TABLE IF NOT EXISTS platform.saas_credit_notes (
    id UUID PRIMARY KEY,
    credit_note_number TEXT NOT NULL UNIQUE,
    invoice_id UUID NOT NULL REFERENCES platform.saas_invoices(id),
    organization_id UUID NOT NULL REFERENCES platform.organizations(id),
    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    currency CHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    reason TEXT NOT NULL CHECK (reason <> ''),
    created_by UUID NOT NULL REFERENCES platform.users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    idempotency_key TEXT NOT NULL UNIQUE
);

CREATE INDEX IF NOT EXISTS idx_saas_credit_notes_invoice
    ON platform.saas_credit_notes (invoice_id, created_at DESC);

CREATE OR REPLACE FUNCTION platform.reject_saas_financial_mutation()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME = 'saas_invoices' AND TG_OP = 'UPDATE' THEN
        IF ROW(OLD.id, OLD.invoice_number, OLD.organization_id, OLD.subscription_agreement_id,
               OLD.agreement_version, OLD.invoice_type, OLD.currency, OLD.subtotal_minor,
               OLD.discount_minor, OLD.tax_minor, OLD.total_minor, OLD.issued_at, OLD.due_at,
               OLD.service_period_start, OLD.service_period_end, OLD.issuer_snapshot_json,
               OLD.notes, OLD.idempotency_key, OLD.created_by, OLD.created_at)
           IS DISTINCT FROM
           ROW(NEW.id, NEW.invoice_number, NEW.organization_id, NEW.subscription_agreement_id,
               NEW.agreement_version, NEW.invoice_type, NEW.currency, NEW.subtotal_minor,
               NEW.discount_minor, NEW.tax_minor, NEW.total_minor, NEW.issued_at, NEW.due_at,
               NEW.service_period_start, NEW.service_period_end, NEW.issuer_snapshot_json,
               NEW.notes, NEW.idempotency_key, NEW.created_by, NEW.created_at) THEN
            RAISE EXCEPTION 'issued SaaS invoice source fields are immutable';
        END IF;
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'SaaS financial history is append-only';
END;
$$;

CREATE TRIGGER trg_saas_invoice_immutable_source
    BEFORE UPDATE OR DELETE ON platform.saas_invoices
    FOR EACH ROW EXECUTE FUNCTION platform.reject_saas_financial_mutation();
CREATE TRIGGER trg_saas_invoice_line_items_immutable
    BEFORE UPDATE OR DELETE ON platform.saas_invoice_line_items
    FOR EACH ROW EXECUTE FUNCTION platform.reject_saas_financial_mutation();
CREATE TRIGGER trg_saas_invoice_events_immutable
    BEFORE UPDATE OR DELETE ON platform.saas_invoice_events
    FOR EACH ROW EXECUTE FUNCTION platform.reject_saas_financial_mutation();
CREATE TRIGGER trg_saas_payments_immutable
    BEFORE UPDATE OR DELETE ON platform.saas_confirmed_payments
    FOR EACH ROW EXECUTE FUNCTION platform.reject_saas_financial_mutation();
CREATE TRIGGER trg_saas_allocations_immutable
    BEFORE UPDATE OR DELETE ON platform.saas_payment_allocations
    FOR EACH ROW EXECUTE FUNCTION platform.reject_saas_financial_mutation();
CREATE TRIGGER trg_saas_credit_notes_immutable
    BEFORE UPDATE OR DELETE ON platform.saas_credit_notes
    FOR EACH ROW EXECUTE FUNCTION platform.reject_saas_financial_mutation();

-- +goose Down
DROP TRIGGER IF EXISTS trg_saas_credit_notes_immutable ON platform.saas_credit_notes;
DROP TRIGGER IF EXISTS trg_saas_allocations_immutable ON platform.saas_payment_allocations;
DROP TRIGGER IF EXISTS trg_saas_payments_immutable ON platform.saas_confirmed_payments;
DROP TRIGGER IF EXISTS trg_saas_invoice_events_immutable ON platform.saas_invoice_events;
DROP TRIGGER IF EXISTS trg_saas_invoice_line_items_immutable ON platform.saas_invoice_line_items;
DROP TRIGGER IF EXISTS trg_saas_invoice_immutable_source ON platform.saas_invoices;
DROP FUNCTION IF EXISTS platform.reject_saas_financial_mutation();
DROP TABLE IF EXISTS platform.saas_credit_notes;
DROP TABLE IF EXISTS platform.saas_credit_note_sequences;
DROP TABLE IF EXISTS platform.saas_payment_allocations;
DROP TABLE IF EXISTS platform.saas_receipt_sequences;
DROP TABLE IF EXISTS platform.saas_confirmed_payments;
DROP TABLE IF EXISTS platform.saas_payment_submissions;
DROP TABLE IF EXISTS platform.saas_invoice_events;
DROP TABLE IF EXISTS platform.saas_invoice_line_items;
DROP TABLE IF EXISTS platform.saas_invoices;
DROP TABLE IF EXISTS platform.saas_invoice_sequences;
DROP TABLE IF EXISTS platform.payment_instruction_methods;
DROP TABLE IF EXISTS platform.billing_issuer_profiles;
DROP INDEX IF EXISTS platform.idx_subscription_agreements_idempotency;
ALTER TABLE platform.subscription_agreements
    DROP COLUMN IF EXISTS idempotency_key,
    DROP COLUMN IF EXISTS created_by,
    DROP COLUMN IF EXISTS custom_terms,
    DROP COLUMN IF EXISTS grace_period_days,
    DROP COLUMN IF EXISTS feature_flags,
    DROP COLUMN IF EXISTS enabled_modules,
    DROP COLUMN IF EXISTS plan_name;
