-- +goose Up
-- P3 (D107): statutory and voluntary schemes (provident fund, EOBI, social security, pension, health insurance,
-- gratuity). Each has an employee and/or employer share (% of basic or gross, or fixed) with a base ceiling and caps;
-- membership is everyone or enrolled staff. Each payslip records what it contributed, for the reports and the ledger.

CREATE TABLE payroll_schemes (
    id                       uuid PRIMARY KEY,
    tenant_id                uuid NOT NULL REFERENCES tenants(id),
    name                     text NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    code                     text NOT NULL CHECK (code ~ '^[A-Z0-9_]{1,12}$'),
    category                 text NOT NULL CHECK (category IN ('provident_fund','eobi','social_security','pension',
                                                               'health_insurance','gratuity','other')),
    base                     text NOT NULL DEFAULT 'basic' CHECK (base IN ('basic','gross')),
    employee_calc            text NOT NULL CHECK (employee_calc IN ('none','percent','fixed')),
    employee_rate_bp         int CHECK (employee_rate_bp BETWEEN 1 AND 10000),
    employee_fixed_minor     bigint CHECK (employee_fixed_minor > 0),
    employer_calc            text NOT NULL CHECK (employer_calc IN ('none','percent','fixed')),
    employer_rate_bp         int CHECK (employer_rate_bp BETWEEN 1 AND 10000),
    employer_fixed_minor     bigint CHECK (employer_fixed_minor > 0),
    base_ceiling_minor       bigint CHECK (base_ceiling_minor > 0),
    employee_cap_minor       bigint CHECK (employee_cap_minor > 0),
    employer_cap_minor       bigint CHECK (employer_cap_minor > 0),
    employee_tax_deductible  boolean NOT NULL DEFAULT false,
    membership               text NOT NULL DEFAULT 'all' CHECK (membership IN ('all','enrolled')),
    is_active                boolean NOT NULL DEFAULT true,
    created_at               timestamptz NOT NULL DEFAULT now(),
    updated_at               timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_payroll_schemes__code UNIQUE (tenant_id, code),
    CONSTRAINT ck_payroll_schemes__employee CHECK (
        (employee_calc = 'percent') = (employee_rate_bp IS NOT NULL) AND (employee_calc = 'fixed') = (employee_fixed_minor IS NOT NULL)),
    CONSTRAINT ck_payroll_schemes__employer CHECK (
        (employer_calc = 'percent') = (employer_rate_bp IS NOT NULL) AND (employer_calc = 'fixed') = (employer_fixed_minor IS NOT NULL)),
    CONSTRAINT ck_payroll_schemes__share CHECK (employee_calc <> 'none' OR employer_calc <> 'none'),
    CONSTRAINT ck_payroll_schemes__gratuity CHECK (category <> 'gratuity' OR employee_calc = 'none')
);
SELECT setup_tenant_table('payroll_schemes');

CREATE TABLE payroll_scheme_members (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants(id),
    scheme_id      uuid NOT NULL REFERENCES payroll_schemes(id) ON DELETE CASCADE,
    employee_id    uuid NOT NULL REFERENCES employees(id),
    member_number  text CHECK (length(member_number) BETWEEN 1 AND 40),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_payroll_scheme_members UNIQUE (scheme_id, employee_id)
);
CREATE INDEX ix_payroll_scheme_members__employee ON payroll_scheme_members (tenant_id, employee_id);
SELECT setup_tenant_table('payroll_scheme_members');

CREATE TABLE payslip_contributions (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    payslip_id      uuid NOT NULL REFERENCES payslips(id) ON DELETE CASCADE,
    payroll_run_id  uuid NOT NULL REFERENCES payroll_runs(id) ON DELETE CASCADE,
    scheme_id       uuid NOT NULL REFERENCES payroll_schemes(id),
    employee_id     uuid NOT NULL REFERENCES employees(id),
    base_minor      bigint NOT NULL CHECK (base_minor >= 0),
    employee_minor  bigint NOT NULL CHECK (employee_minor >= 0),
    employer_minor  bigint NOT NULL CHECK (employer_minor >= 0),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_payslip_contributions UNIQUE (payslip_id, scheme_id)
);
CREATE INDEX ix_payslip_contributions__scheme ON payslip_contributions (tenant_id, scheme_id);
CREATE INDEX ix_payslip_contributions__run ON payslip_contributions (tenant_id, payroll_run_id);
SELECT setup_tenant_table('payslip_contributions');

ALTER TABLE payslips ADD COLUMN employer_minor bigint NOT NULL DEFAULT 0;
ALTER TABLE payroll_runs ADD COLUMN employer_minor bigint NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE payroll_runs DROP COLUMN IF EXISTS employer_minor;
ALTER TABLE payslips DROP COLUMN IF EXISTS employer_minor;
DROP TABLE IF EXISTS payslip_contributions, payroll_scheme_members, payroll_schemes;
