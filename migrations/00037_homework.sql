-- +goose Up
-- 3.10 (D056): homework per section and subject, submissions by guardians or recorded by the teacher, grading.

CREATE TABLE homework (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid NOT NULL REFERENCES branches(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    section_id       uuid NOT NULL REFERENCES sections(id),
    subject_id       uuid NOT NULL REFERENCES subjects(id),
    title            text NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    description      text CHECK (length(description) <= 5000),
    assigned_on      date NOT NULL,
    due_at           timestamptz NOT NULL,
    max_marks        smallint CHECK (max_marks BETWEEN 1 AND 1000),
    allow_late       boolean NOT NULL DEFAULT false,
    status           text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','published')),
    published_at     timestamptz,
    attachments      uuid[] NOT NULL DEFAULT '{}' CHECK (cardinality(attachments) <= 10),
    created_by       uuid REFERENCES users(id),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_homework__section_due ON homework (tenant_id, section_id, due_at DESC, id DESC);
CREATE INDEX ix_homework__due ON homework (tenant_id, due_at DESC, id DESC);
SELECT setup_tenant_table('homework');

CREATE TABLE homework_submissions (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    homework_id  uuid NOT NULL REFERENCES homework(id) ON DELETE CASCADE,
    student_id   uuid NOT NULL REFERENCES students(id),
    status       text NOT NULL CHECK (status IN ('submitted','late','graded','returned')),
    submitted_at timestamptz NOT NULL,
    submitted_by uuid REFERENCES users(id),
    content      text CHECK (length(content) <= 5000),
    attachments  uuid[] NOT NULL DEFAULT '{}' CHECK (cardinality(attachments) <= 5),
    late         boolean NOT NULL DEFAULT false,
    marks        smallint CHECK (marks >= 0),
    feedback     text CHECK (length(feedback) <= 2000),
    graded_by    uuid REFERENCES users(id),
    graded_at    timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_homework_submissions__student UNIQUE (homework_id, student_id)
);
CREATE INDEX ix_homework_submissions__student ON homework_submissions (tenant_id, student_id);
SELECT setup_tenant_table('homework_submissions');

INSERT INTO permissions (code, module, description) VALUES
    ('learning.homework.view', 'learning', 'View all homework and submissions'),
    ('learning.homework.assign', 'learning', 'Set, publish and grade homework for the sections and subjects you teach'),
    ('learning.homework.manage', 'learning', 'Set, publish and grade homework for any section')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r
CROSS JOIN (VALUES ('learning.homework.view'), ('learning.homework.assign'), ('learning.homework.manage')) AS p(code)
WHERE r.is_system AND (r.code IN ('owner','principal','branch_admin')
                       OR (r.code IN ('teacher','class_teacher') AND p.code = 'learning.homework.assign'))
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'learning.homework.%';
DELETE FROM permissions WHERE code LIKE 'learning.homework.%';
DROP TABLE IF EXISTS homework_submissions, homework;
