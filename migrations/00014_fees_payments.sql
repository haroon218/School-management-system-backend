-- +goose Up
-- M07 payments: receipts, allocations to invoices, student credit (advance) balance, late fines and waivers.
-- Financial rows are append-only: amounts never change; reversals and waivers are new facts.

CREATE TABLE payments (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    branch_id         uuid NOT NULL REFERENCES branches(id),
    student_id        uuid NOT NULL REFERENCES students(id),
    payer_guardian_id uuid REFERENCES guardians(id),
    receipt_no        text NOT NULL,
    amount_minor      bigint NOT NULL CHECK (amount_minor > 0),
    mode              text NOT NULL
                      CHECK (mode IN ('cash','cheque','bank_deposit','bank_transfer','card','online','wallet','adjustment')),
    reference         text,
    paid_at           timestamptz NOT NULL,
    received_by       uuid,
    idempotency_key   text,
    status            text NOT NULL DEFAULT 'completed' CHECK (status IN ('completed','reversed')),
    notes             text,
    reversed_reason   text,
    reversed_by       uuid,
    reversed_at       timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_payments__receipt UNIQUE (tenant_id, receipt_no),
    CONSTRAINT ux_payments__idempotency UNIQUE (tenant_id, idempotency_key)
);
CREATE INDEX ix_payments__tenant_paid ON payments (tenant_id, paid_at DESC, id DESC);
CREATE INDEX ix_payments__student ON payments (student_id);
CREATE INDEX ix_payments__branch ON payments (branch_id);
CREATE INDEX ix_payments__guardian ON payments (payer_guardian_id);
SELECT setup_tenant_table('payments');

CREATE TABLE payment_allocations (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    payment_id   uuid NOT NULL REFERENCES payments(id),
    invoice_id   uuid NOT NULL REFERENCES invoices(id),
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_payment_allocations__payment ON payment_allocations (payment_id);
CREATE INDEX ix_payment_allocations__invoice ON payment_allocations (invoice_id);
SELECT setup_tenant_table('payment_allocations');

CREATE TABLE student_credits (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    student_id      uuid NOT NULL REFERENCES students(id),
    source          text NOT NULL CHECK (source IN ('overpayment','adjustment')),
    amount_minor    bigint NOT NULL CHECK (amount_minor > 0),
    remaining_minor bigint NOT NULL CHECK (remaining_minor >= 0),
    payment_id      uuid REFERENCES payments(id),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_student_credits__remaining CHECK (remaining_minor <= amount_minor)
);
CREATE INDEX ix_student_credits__student ON student_credits (student_id) WHERE remaining_minor > 0;
CREATE INDEX ix_student_credits__payment ON student_credits (payment_id);
SELECT setup_tenant_table('student_credits');

CREATE TABLE credit_applications (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    credit_id    uuid NOT NULL REFERENCES student_credits(id),
    invoice_id   uuid NOT NULL REFERENCES invoices(id),
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_credit_applications__credit ON credit_applications (credit_id);
CREATE INDEX ix_credit_applications__invoice ON credit_applications (invoice_id);
SELECT setup_tenant_table('credit_applications');

-- Fines: late_fee rows add to invoices.fine_minor, waiver rows subtract.
CREATE TABLE invoice_fines (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    invoice_id   uuid NOT NULL REFERENCES invoices(id),
    kind         text NOT NULL CHECK (kind IN ('late_fee','waiver')),
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    reason       text,
    created_by   uuid,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_invoice_fines__invoice ON invoice_fines (invoice_id);
SELECT setup_tenant_table('invoice_fines');

-- +goose StatementBegin
CREATE FUNCTION payments_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.amount_minor <> OLD.amount_minor OR NEW.student_id <> OLD.student_id OR NEW.receipt_no <> OLD.receipt_no
       OR NEW.paid_at <> OLD.paid_at OR NEW.mode <> OLD.mode OR (OLD.status = 'reversed' AND NEW.status <> 'reversed') THEN
        RAISE EXCEPTION 'payment % is immutable', OLD.receipt_no USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER trg_payments__immutable BEFORE UPDATE ON payments FOR EACH ROW EXECUTE FUNCTION payments_immutable();
CREATE TRIGGER trg_payments__no_delete BEFORE DELETE ON payments FOR EACH ROW EXECUTE FUNCTION reject_change();
CREATE TRIGGER trg_payment_allocations__frozen BEFORE UPDATE OR DELETE ON payment_allocations FOR EACH ROW EXECUTE FUNCTION reject_change();
CREATE TRIGGER trg_credit_applications__frozen BEFORE UPDATE OR DELETE ON credit_applications FOR EACH ROW EXECUTE FUNCTION reject_change();
CREATE TRIGGER trg_invoice_fines__frozen BEFORE UPDATE OR DELETE ON invoice_fines FOR EACH ROW EXECUTE FUNCTION reject_change();

-- +goose Down
DROP TABLE IF EXISTS invoice_fines;
DROP TABLE IF EXISTS credit_applications;
DROP TABLE IF EXISTS student_credits;
DROP TABLE IF EXISTS payment_allocations;
DROP TABLE IF EXISTS payments;
DROP FUNCTION IF EXISTS payments_immutable();
