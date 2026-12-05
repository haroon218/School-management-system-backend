-- +goose Up
-- 3.12 (D058): a syllabus (units and topics) per class subject and year, and lesson plans per section subject.
-- Coverage is derived from lesson plans marked done.

CREATE TABLE syllabus_units (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid NOT NULL REFERENCES branches(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    class_id         uuid NOT NULL REFERENCES classes(id),
    subject_id       uuid NOT NULL REFERENCES subjects(id),
    parent_id        uuid REFERENCES syllabus_units(id) ON DELETE CASCADE,
    title            text NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    sort             smallint NOT NULL DEFAULT 0,
    planned_periods  smallint CHECK (planned_periods BETWEEN 0 AND 500),
    created_by       uuid REFERENCES users(id),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_syllabus_units__class ON syllabus_units (tenant_id, class_id, subject_id, academic_year_id, sort);
SELECT setup_tenant_table('syllabus_units');

CREATE TABLE lesson_plans (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid NOT NULL REFERENCES branches(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    section_id       uuid NOT NULL REFERENCES sections(id),
    subject_id       uuid NOT NULL REFERENCES subjects(id),
    syllabus_unit_id uuid REFERENCES syllabus_units(id),
    planned_date     date NOT NULL,
    periods          smallint NOT NULL DEFAULT 1 CHECK (periods BETWEEN 1 AND 10),
    title            text NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    objectives       text CHECK (length(objectives) <= 4000),
    content          text CHECK (length(content) <= 10000),
    resources        text CHECK (length(resources) <= 2000),
    status           text NOT NULL DEFAULT 'planned' CHECK (status IN ('planned','done','skipped')),
    completed_at     timestamptz,
    reflection       text CHECK (length(reflection) <= 4000),
    created_by       uuid REFERENCES users(id),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CHECK ((status = 'done') = (completed_at IS NOT NULL))
);
CREATE INDEX ix_lesson_plans__section ON lesson_plans (tenant_id, section_id, subject_id, planned_date);
CREATE INDEX ix_lesson_plans__date ON lesson_plans (tenant_id, planned_date);
CREATE INDEX ix_lesson_plans__unit ON lesson_plans (syllabus_unit_id) WHERE syllabus_unit_id IS NOT NULL;
SELECT setup_tenant_table('lesson_plans');

INSERT INTO permissions (code, module, description) VALUES
    ('learning.plan.view', 'learning', 'View all syllabi, lesson plans and syllabus coverage'),
    ('learning.plan.assign', 'learning', 'Write lesson plans and syllabi for the sections and subjects you teach'),
    ('learning.plan.manage', 'learning', 'Write lesson plans and syllabi for any class')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r
CROSS JOIN (VALUES ('learning.plan.view'), ('learning.plan.assign'), ('learning.plan.manage')) AS p(code)
WHERE r.is_system AND (r.code IN ('owner','principal','branch_admin')
                       OR (r.code IN ('teacher','class_teacher') AND p.code = 'learning.plan.assign'))
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'learning.plan.%';
DELETE FROM permissions WHERE code LIKE 'learning.plan.%';
DROP TABLE IF EXISTS lesson_plans, syllabus_units;
