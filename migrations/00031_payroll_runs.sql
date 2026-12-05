-- +goose Up
-- Payroll runs and payslips (3.4, D050). Days are numeric(5,1) in half-day steps.
CREATE TABLE employee_pay_accounts (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    employee_id     uuid NOT NULL REFERENCES employees(id),
    pay_mode        text NOT NULL DEFAULT 'bank' CHECK (pay_mode IN ('bank','cash','cheque')),
    bank_name       text CHECK (length(bank_name) <= 80),
    account_title   text CHECK (length(account_title) <= 120),
    account_number  text CHECK (length(account_number) <= 40),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_employee_pay_accounts__employee UNIQUE (employee_id),
    CHECK (pay_mode <> 'bank' OR (bank_name IS NOT NULL AND account_number IS NOT NULL))
);
SELECT setup_tenant_table('employee_pay_accounts');

CREATE TABLE payroll_runs (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    branch_id         uuid NOT NULL REFERENCES branches(id),
    period            date NOT NULL CHECK (extract(day FROM period) = 1),
    status            text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','computed','approved','paid','locked')),
    employees         int NOT NULL DEFAULT 0,
    gross_minor       bigint NOT NULL DEFAULT 0,
    deductions_minor  bigint NOT NULL DEFAULT 0,
    net_minor         bigint NOT NULL DEFAULT 0,
    skipped           jsonb NOT NULL DEFAULT '[]',
    note              text CHECK (length(note) <= 500),
    created_by        uuid,
    computed_at       timestamptz,
    computed_by       uuid,
    approved_at       timestamptz,
    approved_by       uuid,
    paid_on           date,
    payment_ref       text CHECK (length(payment_ref) <= 120),
    paid_by           uuid,
    locked_at         timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_payroll_runs__period UNIQUE (tenant_id, branch_id, period)
);
SELECT setup_tenant_table('payroll_runs');

CREATE TABLE payslips (
    id                 uuid PRIMARY KEY,
    tenant_id          uuid NOT NULL REFERENCES tenants(id),
    payroll_run_id     uuid NOT NULL REFERENCES payroll_runs(id) ON DELETE CASCADE,
    employee_id        uuid NOT NULL REFERENCES employees(id),
    employee_name      text NOT NULL,
    employee_code      text NOT NULL,
    designation_name   text NOT NULL DEFAULT '',
    days_in_month      smallint NOT NULL,
    payable_days       numeric(5,1) NOT NULL,
    unpaid_leave_days  numeric(5,1) NOT NULL DEFAULT 0,
    absent_days        numeric(5,1) NOT NULL DEFAULT 0,
    lines              jsonb NOT NULL,
    gross_minor        bigint NOT NULL,
    deductions_minor   bigint NOT NULL,
    net_minor          bigint NOT NULL CHECK (net_minor >= 0),
    pay_mode           text NOT NULL DEFAULT 'cash',
    bank_name          text,
    account_title      text,
    account_number     text,
    notified_at        timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_payslips__employee UNIQUE (payroll_run_id, employee_id)
);
CREATE INDEX ix_payslips__employee ON payslips (tenant_id, employee_id);
SELECT setup_tenant_table('payslips');

INSERT INTO permissions (code, module, description) VALUES
    ('payroll.run.view', 'payroll', 'View payroll runs and payslips'),
    ('payroll.run.manage', 'payroll', 'Create and compute payroll runs, mark them paid, download bank files'),
    ('payroll.run.approve', 'payroll', 'Approve or reopen computed payroll runs'),
    ('payroll.payslip.own', 'payroll', 'See and download your own payslips')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r
JOIN (VALUES
    ('payroll.run.view', ARRAY['owner','principal','accountant','hr_manager']),
    ('payroll.run.manage', ARRAY['owner','principal','accountant']),
    ('payroll.run.approve', ARRAY['owner','principal']),
    ('payroll.payslip.own', ARRAY['owner','principal','branch_admin','accountant','hr_manager','teacher','class_teacher','receptionist'])
) AS p(code, roles) ON r.code = ANY(p.roles)
WHERE r.is_system
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code IN ('payroll.run.view', 'payroll.run.manage', 'payroll.run.approve', 'payroll.payslip.own');
DELETE FROM permissions WHERE code IN ('payroll.run.view', 'payroll.run.manage', 'payroll.run.approve', 'payroll.payslip.own');
DROP TABLE IF EXISTS payslips, payroll_runs, employee_pay_accounts;
