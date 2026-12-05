-- +goose Up
-- Staff leave (3.1, D047). Day amounts are numeric(5,1) in half-day steps.
CREATE TABLE leave_types (
    id                 uuid PRIMARY KEY,
    tenant_id          uuid NOT NULL REFERENCES tenants(id),
    name               text NOT NULL CHECK (length(name) BETWEEN 1 AND 60),
    code               text NOT NULL CHECK (code ~ '^[A-Z0-9_]{1,10}$'),
    yearly_quota       numeric(5,1) NOT NULL DEFAULT 0 CHECK (yearly_quota >= 0 AND yearly_quota * 2 = trunc(yearly_quota * 2)),
    is_paid            boolean NOT NULL DEFAULT true,
    carry_forward_max  numeric(5,1) NOT NULL DEFAULT 0 CHECK (carry_forward_max >= 0 AND carry_forward_max * 2 = trunc(carry_forward_max * 2)),
    applies_to         text NOT NULL DEFAULT 'staff' CHECK (applies_to IN ('staff','student','both')),
    is_active          boolean NOT NULL DEFAULT true,
    sort               int NOT NULL DEFAULT 0,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_leave_types__code UNIQUE (tenant_id, code)
);
SELECT setup_tenant_table('leave_types');

CREATE TABLE leave_balances (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants(id),
    employee_id    uuid NOT NULL REFERENCES employees(id),
    leave_type_id  uuid NOT NULL REFERENCES leave_types(id),
    year           smallint NOT NULL,
    allocated      numeric(5,1) NOT NULL DEFAULT 0,
    used           numeric(5,1) NOT NULL DEFAULT 0 CHECK (used >= 0),
    carried        numeric(5,1) NOT NULL DEFAULT 0 CHECK (carried >= 0),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_leave_balances__key UNIQUE (employee_id, leave_type_id, year)
);
CREATE INDEX ix_leave_balances__tenant ON leave_balances (tenant_id, year);
SELECT setup_tenant_table('leave_balances');

CREATE TABLE leave_requests (
    id                    uuid PRIMARY KEY,
    tenant_id             uuid NOT NULL REFERENCES tenants(id),
    branch_id             uuid NOT NULL REFERENCES branches(id),
    requester_type        text NOT NULL DEFAULT 'employee' CHECK (requester_type IN ('employee','student')),
    employee_id           uuid REFERENCES employees(id),
    student_id            uuid REFERENCES students(id),
    leave_type_id         uuid REFERENCES leave_types(id),
    from_date             date NOT NULL,
    to_date               date NOT NULL,
    half_day              boolean NOT NULL DEFAULT false,
    days                  numeric(5,1) NOT NULL CHECK (days > 0),
    reason                text NOT NULL DEFAULT '' CHECK (length(reason) <= 1000),
    status                text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected','cancelled')),
    approver_id           uuid,
    decided_at            timestamptz,
    decision_note         text,
    requested_by_user_id  uuid NOT NULL,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    CHECK (to_date >= from_date),
    CHECK ((requester_type = 'employee') = (employee_id IS NOT NULL))
);
CREATE INDEX ix_leave_requests__employee ON leave_requests (tenant_id, employee_id, from_date);
CREATE INDEX ix_leave_requests__status ON leave_requests (tenant_id, status, from_date);
SELECT setup_tenant_table('leave_requests');

INSERT INTO permissions (code, module, description) VALUES
    ('hr.leave.apply', 'hr', 'Apply for your own leave'),
    ('hr.leave.approve', 'hr', 'Approve or reject staff leave requests'),
    ('hr.leave.manage', 'hr', 'Manage leave types and balances; apply for leave on behalf of staff')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r
JOIN (VALUES
    ('hr.leave.apply', ARRAY['owner','principal','branch_admin','accountant','hr_manager','teacher','class_teacher','receptionist']),
    ('hr.leave.approve', ARRAY['owner','principal','branch_admin','hr_manager']),
    ('hr.leave.manage', ARRAY['owner','principal','hr_manager'])
) AS p(code, roles) ON r.code = ANY(p.roles)
WHERE r.is_system
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code IN ('hr.leave.apply', 'hr.leave.approve', 'hr.leave.manage');
DELETE FROM permissions WHERE code IN ('hr.leave.apply', 'hr.leave.approve', 'hr.leave.manage');
DROP TABLE IF EXISTS leave_requests, leave_balances, leave_types;
