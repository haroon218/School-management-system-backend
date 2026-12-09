-- +goose Up
-- P4 (D108): bulk increments (a batch of salary revisions) and arrears paid in a later run for months already
-- approved on the old salary.

CREATE TABLE payroll_increments (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    label           text NOT NULL CHECK (length(label) BETWEEN 1 AND 80),
    effective_from  date NOT NULL,
    mode            text NOT NULL CHECK (mode IN ('percent', 'fixed')),
    target          text NOT NULL CHECK (target IN ('basic', 'earnings')),
    rate_bp         integer CHECK (rate_bp BETWEEN -5000 AND 20000),
    amount_minor    bigint,
    round_to_minor  bigint NOT NULL DEFAULT 0 CHECK (round_to_minor >= 0),
    filters         jsonb NOT NULL DEFAULT '{}'::jsonb,
    employees       integer NOT NULL DEFAULT 0,
    gross_before_minor bigint NOT NULL DEFAULT 0,
    gross_after_minor  bigint NOT NULL DEFAULT 0,
    created_by      uuid REFERENCES users(id),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_payroll_increments__value CHECK (
        (mode = 'percent' AND rate_bp IS NOT NULL AND amount_minor IS NULL) OR
        (mode = 'fixed' AND target = 'basic' AND amount_minor IS NOT NULL AND rate_bp IS NULL))
);
CREATE INDEX ix_payroll_increments__tenant ON payroll_increments (tenant_id, created_at DESC);
SELECT setup_tenant_table('payroll_increments');

ALTER TABLE employee_salaries
    ADD COLUMN increment_id uuid REFERENCES payroll_increments(id) ON DELETE SET NULL;

CREATE TABLE payroll_arrears (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    payroll_run_id  uuid NOT NULL REFERENCES payroll_runs(id) ON DELETE CASCADE,
    payslip_id      uuid NOT NULL REFERENCES payslips(id) ON DELETE CASCADE,
    employee_id     uuid NOT NULL REFERENCES employees(id),
    period          date NOT NULL,
    amount_minor    bigint NOT NULL CHECK (amount_minor <> 0),
    taxable_minor   bigint NOT NULL DEFAULT 0,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_payroll_arrears UNIQUE (payslip_id, period)
);
CREATE INDEX ix_payroll_arrears__employee ON payroll_arrears (tenant_id, employee_id, period);
SELECT setup_tenant_table('payroll_arrears');

-- +goose Down
DROP TABLE IF EXISTS payroll_arrears;
ALTER TABLE employee_salaries DROP COLUMN IF EXISTS increment_id;
DROP TABLE IF EXISTS payroll_increments;
