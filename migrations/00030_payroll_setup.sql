-- +goose Up
-- Payroll setup (3.3, D049): salary components, structures and employee salary revisions.
-- Rates are basis points (4500 = 45 %), money is minor units.
CREATE TABLE salary_components (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    name        text NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    code        text NOT NULL CHECK (code ~ '^[A-Z0-9_]{1,12}$'),
    kind        text NOT NULL CHECK (kind IN ('earning','deduction')),
    calc        text NOT NULL CHECK (calc IN ('fixed','percent_of_basic')),
    rate_bp     int CHECK (rate_bp BETWEEN 0 AND 100000),
    is_basic    boolean NOT NULL DEFAULT false,
    is_taxable  boolean NOT NULL DEFAULT true,
    is_active   boolean NOT NULL DEFAULT true,
    sort        int NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_salary_components__code UNIQUE (tenant_id, code),
    CONSTRAINT ck_salary_components__rate CHECK ((calc = 'percent_of_basic') = (rate_bp IS NOT NULL)),
    CONSTRAINT ck_salary_components__basic CHECK (NOT is_basic OR (kind = 'earning' AND calc = 'fixed'))
);
CREATE UNIQUE INDEX ux_salary_components__basic ON salary_components (tenant_id) WHERE is_basic;
SELECT setup_tenant_table('salary_components');

CREATE TABLE salary_structures (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    description  text CHECK (length(description) <= 500),
    is_active    boolean NOT NULL DEFAULT true,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_salary_structures__name UNIQUE (tenant_id, name)
);
SELECT setup_tenant_table('salary_structures');

CREATE TABLE salary_structure_lines (
    id                   uuid PRIMARY KEY,
    tenant_id            uuid NOT NULL REFERENCES tenants(id),
    salary_structure_id  uuid NOT NULL REFERENCES salary_structures(id) ON DELETE CASCADE,
    component_id         uuid NOT NULL REFERENCES salary_components(id),
    amount_minor         bigint CHECK (amount_minor >= 0),
    rate_bp              int CHECK (rate_bp BETWEEN 0 AND 100000),
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_salary_structure_lines UNIQUE (salary_structure_id, component_id)
);
SELECT setup_tenant_table('salary_structure_lines');

-- One row per revision; effective_to is set when a later revision starts. lines is the computed breakdown
-- [{component_id, code, name, kind, amount_minor}] so history never changes when components are edited.
CREATE TABLE employee_salaries (
    id                   uuid PRIMARY KEY,
    tenant_id            uuid NOT NULL REFERENCES tenants(id),
    employee_id          uuid NOT NULL REFERENCES employees(id),
    salary_structure_id  uuid NOT NULL REFERENCES salary_structures(id),
    effective_from       date NOT NULL,
    effective_to         date,
    amounts              jsonb NOT NULL DEFAULT '{}'::jsonb,
    lines                jsonb NOT NULL,
    gross_minor          bigint NOT NULL CHECK (gross_minor >= 0),
    deductions_minor     bigint NOT NULL CHECK (deductions_minor >= 0),
    net_minor            bigint NOT NULL,
    reason               text CHECK (length(reason) <= 300),
    created_by           uuid,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_employee_salaries__dates CHECK (effective_to IS NULL OR effective_to >= effective_from),
    CONSTRAINT ux_employee_salaries__from UNIQUE (tenant_id, employee_id, effective_from)
);
CREATE INDEX ix_employee_salaries__employee ON employee_salaries (tenant_id, employee_id, effective_from DESC);
SELECT setup_tenant_table('employee_salaries');

INSERT INTO permissions (code, module, description) VALUES
    ('payroll.setup.manage', 'payroll', 'Manage salary components and salary structures'),
    ('payroll.salary.view', 'payroll', 'View staff salaries and their revision history'),
    ('payroll.salary.manage', 'payroll', 'Assign and revise staff salaries')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r
JOIN (VALUES
    ('payroll.setup.manage', ARRAY['owner','principal','accountant']),
    ('payroll.salary.view', ARRAY['owner','principal','accountant','hr_manager']),
    ('payroll.salary.manage', ARRAY['owner','principal','accountant','hr_manager'])
) AS p(code, roles) ON r.code = ANY(p.roles)
WHERE r.is_system
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'payroll.%';
DELETE FROM permissions WHERE code IN ('payroll.setup.manage','payroll.salary.view','payroll.salary.manage');
DROP TABLE IF EXISTS employee_salaries;
DROP TABLE IF EXISTS salary_structure_lines;
DROP TABLE IF EXISTS salary_structures;
DROP TABLE IF EXISTS salary_components;
