-- +goose Up
-- P1 (D105): one-time earnings and deductions per payroll run, and per-run overrides of loan/advance recovery.

CREATE TABLE payroll_adjustments (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    payroll_run_id  uuid NOT NULL REFERENCES payroll_runs(id) ON DELETE CASCADE,
    employee_id     uuid NOT NULL REFERENCES employees(id),
    kind            text NOT NULL CHECK (kind IN ('earning', 'deduction')),
    category        text NOT NULL CHECK (category IN ('bonus', 'arrears', 'allowance', 'overtime', 'fine', 'recovery', 'other')),
    label           text NOT NULL CHECK (length(label) BETWEEN 1 AND 60),
    amount_minor    bigint NOT NULL CHECK (amount_minor > 0),
    is_taxable      boolean NOT NULL DEFAULT false,
    note            text NOT NULL DEFAULT '',
    created_by      uuid REFERENCES users(id),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_payroll_adjustments__kind CHECK (
        (kind = 'earning' AND category IN ('bonus', 'arrears', 'allowance', 'overtime', 'other')) OR
        (kind = 'deduction' AND category IN ('fine', 'recovery', 'other') AND NOT is_taxable))
);
CREATE INDEX ix_payroll_adjustments__run ON payroll_adjustments (tenant_id, payroll_run_id, employee_id);
SELECT setup_tenant_table('payroll_adjustments');

CREATE TABLE payroll_recovery_overrides (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    payroll_run_id  uuid NOT NULL REFERENCES payroll_runs(id) ON DELETE CASCADE,
    loan_id         uuid NOT NULL REFERENCES employee_loans(id) ON DELETE CASCADE,
    amount_minor    bigint NOT NULL CHECK (amount_minor >= 0),
    note            text NOT NULL DEFAULT '',
    created_by      uuid REFERENCES users(id),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_payroll_recovery_overrides UNIQUE (payroll_run_id, loan_id)
);
SELECT setup_tenant_table('payroll_recovery_overrides');

-- +goose Down
DROP TABLE IF EXISTS payroll_recovery_overrides, payroll_adjustments;
