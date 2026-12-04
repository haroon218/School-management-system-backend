-- +goose Up
-- M10 results (2.4): computed results per exam and per weighted aggregation of exams, with per-subject rows,
-- ranks (ties share a rank), remarks and publication (D036).
CREATE TABLE result_aggregations (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid NOT NULL REFERENCES branches(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    name             text NOT NULL,
    class_ids        uuid[] NOT NULL,
    components       jsonb NOT NULL,  -- [{"exam_id":"…","weight":30}]
    grading_scale_id uuid NOT NULL REFERENCES grading_scales(id),
    status           text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','computed','published','locked')),
    computed_at      timestamptz,
    published_at     timestamptz,
    created_by       uuid,
    updated_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_result_aggregations__branch_year_name ON result_aggregations (branch_id, academic_year_id, lower(name));
CREATE INDEX ix_result_aggregations__tenant_branch_year ON result_aggregations (tenant_id, branch_id, academic_year_id);
CREATE INDEX ix_result_aggregations__scale ON result_aggregations (grading_scale_id);
SELECT setup_tenant_table('result_aggregations');

ALTER TABLE exams ADD COLUMN computed_at timestamptz, ADD COLUMN published_at timestamptz;

CREATE TABLE results (
    id                 uuid PRIMARY KEY,
    tenant_id          uuid NOT NULL REFERENCES tenants(id),
    exam_id            uuid REFERENCES exams(id) ON DELETE CASCADE,
    aggregation_id     uuid REFERENCES result_aggregations(id) ON DELETE CASCADE,
    enrollment_id      uuid NOT NULL REFERENCES enrollments(id),
    class_id           uuid NOT NULL REFERENCES classes(id),
    section_id         uuid REFERENCES sections(id),
    total_obtained     numeric(8,2) NOT NULL,
    total_max          numeric(8,2) NOT NULL,
    percentage         numeric(5,2) NOT NULL,
    grade              text,
    gpa                numeric(3,2),
    result             text NOT NULL CHECK (result IN ('pass','fail','compartment','withheld')),
    failed_subjects    int NOT NULL DEFAULT 0,
    section_rank       int,
    class_rank         int,
    attendance_percent numeric(5,2),
    teacher_remarks    text,
    principal_remarks  text,
    published_at       timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_results__one_source CHECK ((exam_id IS NULL) <> (aggregation_id IS NULL))
);
CREATE UNIQUE INDEX ux_results__exam_enrollment ON results (exam_id, enrollment_id) WHERE exam_id IS NOT NULL;
CREATE UNIQUE INDEX ux_results__aggregation_enrollment ON results (aggregation_id, enrollment_id) WHERE aggregation_id IS NOT NULL;
CREATE INDEX ix_results__enrollment ON results (tenant_id, enrollment_id);
CREATE INDEX ix_results__class ON results (class_id);
CREATE INDEX ix_results__section ON results (section_id);
SELECT setup_tenant_table('results');

CREATE TABLE result_subjects (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    result_id   uuid NOT NULL REFERENCES results(id) ON DELETE CASCADE,
    subject_id  uuid NOT NULL REFERENCES subjects(id),
    mode        text NOT NULL CHECK (mode IN ('marks','grade')),
    obtained    numeric(8,2),
    max         numeric(8,2),
    pass_marks  numeric(8,2),
    percentage  numeric(5,2),
    grade       text,
    grade_point numeric(3,2),
    is_pass     boolean NOT NULL,
    status      text NOT NULL DEFAULT 'sat' CHECK (status IN ('sat','absent','exempt','missing')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_result_subjects__result_subject UNIQUE (result_id, subject_id)
);
CREATE INDEX ix_result_subjects__subject ON result_subjects (subject_id);
SELECT setup_tenant_table('result_subjects');

INSERT INTO permissions (code, module, description) VALUES
    ('exams.results.view', 'exams', 'View computed results, ranks and analytics'),
    ('exams.results.manage', 'exams', 'Compute, publish and lock results; manage weighted aggregations'),
    ('exams.results.remark', 'exams', 'Write class-teacher remarks on results (principal remarks need results.manage)')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, g.code
FROM roles r
JOIN (VALUES
    ('owner', 'exams.results.view'), ('owner', 'exams.results.manage'), ('owner', 'exams.results.remark'),
    ('principal', 'exams.results.view'), ('principal', 'exams.results.manage'), ('principal', 'exams.results.remark'),
    ('branch_admin', 'exams.results.view'), ('branch_admin', 'exams.results.manage'), ('branch_admin', 'exams.results.remark'),
    ('teacher', 'exams.results.view'),
    ('class_teacher', 'exams.results.view'), ('class_teacher', 'exams.results.remark')
) AS g(role_code, code) ON g.role_code = r.code
WHERE r.is_system
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'exams.results.%';
DELETE FROM permissions WHERE code LIKE 'exams.results.%';
DROP TABLE IF EXISTS result_subjects;
DROP TABLE IF EXISTS results;
ALTER TABLE exams DROP COLUMN IF EXISTS computed_at, DROP COLUMN IF EXISTS published_at;
DROP TABLE IF EXISTS result_aggregations;
