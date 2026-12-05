-- +goose Up
-- 4.9 (D067): clubs and co-curricular activities per branch and academic year, with a teacher in charge, a weekly
-- schedule, an optional capacity and an optional one-time activity fee billed when a student joins.
CREATE TABLE activities (
    id                    uuid PRIMARY KEY,
    tenant_id             uuid NOT NULL REFERENCES tenants(id),
    branch_id             uuid NOT NULL REFERENCES branches(id),
    academic_year_id      uuid NOT NULL REFERENCES academic_years(id),
    name                  text NOT NULL,
    type                  text NOT NULL CHECK (type IN ('club','sport','art','music','academic','other')),
    description           text,
    incharge_employee_id  uuid REFERENCES employees(id),
    venue                 text,
    schedule              jsonb NOT NULL DEFAULT '[]',
    capacity              int CHECK (capacity > 0),
    fee_minor             bigint NOT NULL DEFAULT 0 CHECK (fee_minor >= 0),
    status                text NOT NULL DEFAULT 'active' CHECK (status IN ('active','archived')),
    created_by            uuid REFERENCES users(id),
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_activities__name ON activities (tenant_id, branch_id, academic_year_id, lower(name));
SELECT setup_tenant_table('activities');

CREATE TABLE activity_members (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    activity_id  uuid NOT NULL REFERENCES activities(id),
    student_id   uuid NOT NULL REFERENCES students(id),
    role         text,
    joined_on    date NOT NULL,
    left_on      date CHECK (left_on IS NULL OR left_on >= joined_on),
    invoice_id   uuid REFERENCES invoices(id),
    added_by     uuid REFERENCES users(id),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_activity_members__current ON activity_members (tenant_id, activity_id, student_id) WHERE left_on IS NULL;
CREATE INDEX ix_activity_members__student ON activity_members (tenant_id, student_id);
SELECT setup_tenant_table('activity_members');

INSERT INTO permissions (code, module, description) VALUES
    ('activities.view', 'activities', 'See clubs and activities and their members'),
    ('activities.manage', 'activities', 'Set up clubs and activities and manage any activity''s members'),
    ('activities.members.manage', 'activities', 'Manage the members of the activities you are in charge of')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('activities.view'), ('activities.manage'), ('activities.members.manage')) AS p(code)
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('activities.view'), ('activities.members.manage')) AS p(code)
WHERE r.is_system AND r.code IN ('teacher','class_teacher')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code IN ('activities.view','activities.manage','activities.members.manage');
DELETE FROM permissions WHERE code IN ('activities.view','activities.manage','activities.members.manage');
DROP TABLE IF EXISTS activity_members, activities;
