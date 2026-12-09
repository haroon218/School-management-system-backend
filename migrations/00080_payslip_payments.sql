-- +goose Up
-- P5 (D109): holding a payslip, the pay mode per payslip, and payments per payslip (part payments allowed).

ALTER TABLE payslips
    ADD COLUMN held        boolean NOT NULL DEFAULT false,
    ADD COLUMN hold_reason text CHECK (length(hold_reason) <= 300),
    ADD COLUMN held_at     timestamptz,
    ADD COLUMN held_by     uuid REFERENCES users(id),
    ADD COLUMN paid_minor  bigint NOT NULL DEFAULT 0 CHECK (paid_minor >= 0);
ALTER TABLE payslips ADD CONSTRAINT ck_payslips__pay_mode CHECK (pay_mode IN ('bank', 'cash', 'cheque'));
ALTER TABLE payslips ADD CONSTRAINT ck_payslips__paid CHECK (paid_minor <= net_minor);

CREATE TABLE payslip_payments (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    payroll_run_id  uuid NOT NULL REFERENCES payroll_runs(id) ON DELETE CASCADE,
    payslip_id      uuid NOT NULL REFERENCES payslips(id) ON DELETE CASCADE,
    amount_minor    bigint NOT NULL CHECK (amount_minor > 0),
    paid_on         date NOT NULL,
    mode            text NOT NULL CHECK (mode IN ('bank', 'cash', 'cheque')),
    reference       text CHECK (length(reference) <= 120),
    created_by      uuid REFERENCES users(id),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_payslip_payments__slip ON payslip_payments (tenant_id, payslip_id);
CREATE INDEX ix_payslip_payments__run ON payslip_payments (tenant_id, payroll_run_id);
SELECT setup_tenant_table('payslip_payments');

-- Runs already paid were paid in full on the run's date.
INSERT INTO payslip_payments (id, tenant_id, payroll_run_id, payslip_id, amount_minor, paid_on, mode, reference, created_by)
SELECT gen_random_uuid(), p.tenant_id, p.payroll_run_id, p.id, p.net_minor, r.paid_on, p.pay_mode, r.payment_ref, r.paid_by
FROM payslips p JOIN payroll_runs r ON r.id = p.payroll_run_id
WHERE r.status IN ('paid', 'locked') AND r.paid_on IS NOT NULL AND p.net_minor > 0;
UPDATE payslips p SET paid_minor = p.net_minor
FROM payroll_runs r WHERE r.id = p.payroll_run_id AND r.status IN ('paid', 'locked') AND r.paid_on IS NOT NULL;

-- +goose Down
DROP TABLE IF EXISTS payslip_payments;
ALTER TABLE payslips DROP CONSTRAINT IF EXISTS ck_payslips__paid, DROP CONSTRAINT IF EXISTS ck_payslips__pay_mode,
    DROP COLUMN IF EXISTS paid_minor, DROP COLUMN IF EXISTS held_by, DROP COLUMN IF EXISTS held_at,
    DROP COLUMN IF EXISTS hold_reason, DROP COLUMN IF EXISTS held;
