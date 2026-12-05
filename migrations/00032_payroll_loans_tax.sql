-- +goose Up
-- Loans, advances and income tax (3.5, D051).
CREATE TABLE employee_loans (
    id                 uuid PRIMARY KEY,
    tenant_id          uuid NOT NULL REFERENCES tenants(id),
    employee_id        uuid NOT NULL REFERENCES employees(id),
    kind               text NOT NULL CHECK (kind IN ('loan','advance')),
    principal_minor    bigint NOT NULL CHECK (principal_minor > 0),
    installment_minor  bigint NOT NULL CHECK (installment_minor > 0 AND installment_minor <= principal_minor),
    start_period       date NOT NULL CHECK (extract(day FROM start_period) = 1),
    reason             text CHECK (length(reason) <= 300),
    status             text NOT NULL DEFAULT 'active' CHECK (status IN ('active','cancelled')),
    cancelled_at       timestamptz,
    created_by         uuid,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_employee_loans__employee ON employee_loans (tenant_id, employee_id);
SELECT setup_tenant_table('employee_loans');

-- One row per payslip that recovered part of a loan; goes away with the payslip when a run is recomputed or deleted.
CREATE TABLE loan_recoveries (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    loan_id         uuid NOT NULL REFERENCES employee_loans(id),
    payslip_id      uuid NOT NULL REFERENCES payslips(id) ON DELETE CASCADE,
    period          date NOT NULL,
    amount_minor    bigint NOT NULL CHECK (amount_minor > 0),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_loan_recoveries__payslip UNIQUE (loan_id, payslip_id)
);
CREATE INDEX ix_loan_recoveries__loan ON loan_recoveries (tenant_id, loan_id);
SELECT setup_tenant_table('loan_recoveries');

-- Yearly income tax slabs: tax = fixed + rate × (income − from) for the slab the income falls in.
CREATE TABLE tax_slabs (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    fiscal_year   smallint NOT NULL,           -- the calendar year the fiscal year starts in
    from_minor    bigint NOT NULL CHECK (from_minor >= 0),
    to_minor      bigint CHECK (to_minor IS NULL OR to_minor > from_minor),
    fixed_minor   bigint NOT NULL DEFAULT 0 CHECK (fixed_minor >= 0),
    rate_bp       int NOT NULL DEFAULT 0 CHECK (rate_bp BETWEEN 0 AND 10000),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_tax_slabs__from UNIQUE (tenant_id, fiscal_year, from_minor)
);
SELECT setup_tenant_table('tax_slabs');

-- Taxable earnings per payslip, for the yearly tax certificate.
ALTER TABLE payslips ADD COLUMN taxable_minor bigint NOT NULL DEFAULT 0;

INSERT INTO permissions (code, module, description) VALUES
    ('payroll.loan.manage', 'payroll', 'Record and cancel staff loans and salary advances')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'payroll.loan.manage'
FROM roles r
WHERE r.is_system AND r.code IN ('owner','principal','accountant')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code = 'payroll.loan.manage';
DELETE FROM permissions WHERE code = 'payroll.loan.manage';
DROP TABLE IF EXISTS tax_slabs, loan_recoveries, employee_loans;
ALTER TABLE payslips DROP COLUMN IF EXISTS taxable_minor;
