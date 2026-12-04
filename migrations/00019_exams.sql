-- +goose Up
-- M10 exams (2.3): grading scales, assessment types, exams with their classes and date sheet (papers,
-- invigilators), and marks entry per paper × section with a draft → submitted → approved workflow (mark_sheets).
-- Results, aggregations and report cards arrive in 2.4.

CREATE TABLE grading_scales (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    name       text NOT NULL,
    type       text NOT NULL DEFAULT 'grade' CHECK (type IN ('grade','gpa')),
    is_default boolean NOT NULL DEFAULT false,
    created_by uuid,
    updated_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_grading_scales__tenant_name ON grading_scales (tenant_id, lower(name));
CREATE UNIQUE INDEX ux_grading_scales__one_default ON grading_scales (tenant_id) WHERE is_default;
SELECT setup_tenant_table('grading_scales');

CREATE TABLE grading_scale_bands (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    grading_scale_id uuid NOT NULL REFERENCES grading_scales(id) ON DELETE CASCADE,
    min_percent      numeric(5,2) NOT NULL CHECK (min_percent >= 0 AND min_percent <= 100),
    max_percent      numeric(5,2) NOT NULL CHECK (max_percent >= 0 AND max_percent <= 100),
    grade            text NOT NULL,
    grade_point      numeric(3,2),
    remark           text,
    is_fail          boolean NOT NULL DEFAULT false,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_grading_scale_bands__range CHECK (max_percent >= min_percent),
    CONSTRAINT ux_grading_scale_bands__scale_grade UNIQUE (grading_scale_id, grade)
);
CREATE INDEX ix_grading_scale_bands__scale ON grading_scale_bands (grading_scale_id);
SELECT setup_tenant_table('grading_scale_bands');

CREATE TABLE assessment_types (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants(id),
    name           text NOT NULL,
    code           text NOT NULL CHECK (code IN ('term','midterm','final','monthly_test','class_test','quiz','practical','project','assignment')),
    default_weight numeric(5,2) CHECK (default_weight >= 0 AND default_weight <= 100),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_assessment_types__tenant_name ON assessment_types (tenant_id, lower(name));
SELECT setup_tenant_table('assessment_types');

CREATE TABLE exams (
    id                 uuid PRIMARY KEY,
    tenant_id          uuid NOT NULL REFERENCES tenants(id),
    branch_id          uuid NOT NULL REFERENCES branches(id),
    academic_year_id   uuid NOT NULL REFERENCES academic_years(id),
    term_id            uuid REFERENCES terms(id),
    assessment_type_id uuid NOT NULL REFERENCES assessment_types(id),
    name               text NOT NULL,
    start_date         date,
    end_date           date,
    status             text NOT NULL DEFAULT 'draft'
                       CHECK (status IN ('draft','scheduled','ongoing','marks_entry','computed','published','locked')),
    grading_scale_id   uuid NOT NULL REFERENCES grading_scales(id),
    block_defaulters   boolean NOT NULL DEFAULT false,
    created_by         uuid,
    updated_by         uuid,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_exams__dates CHECK (end_date IS NULL OR start_date IS NULL OR end_date >= start_date)
);
CREATE UNIQUE INDEX ux_exams__branch_year_name ON exams (branch_id, academic_year_id, lower(name));
CREATE INDEX ix_exams__tenant_branch_year ON exams (tenant_id, branch_id, academic_year_id);
CREATE INDEX ix_exams__type ON exams (assessment_type_id);
CREATE INDEX ix_exams__scale ON exams (grading_scale_id);
CREATE INDEX ix_exams__term ON exams (term_id);
SELECT setup_tenant_table('exams');

CREATE TABLE exam_classes (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    exam_id    uuid NOT NULL REFERENCES exams(id) ON DELETE CASCADE,
    class_id   uuid NOT NULL REFERENCES classes(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_exam_classes__exam_class UNIQUE (exam_id, class_id)
);
CREATE INDEX ix_exam_classes__class ON exam_classes (class_id);
SELECT setup_tenant_table('exam_classes');

CREATE TABLE exam_papers (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    exam_id    uuid NOT NULL REFERENCES exams(id) ON DELETE CASCADE,
    class_id   uuid NOT NULL REFERENCES classes(id),
    subject_id uuid NOT NULL REFERENCES subjects(id),
    date       date,
    start_time time,
    end_time   time,
    room_id    uuid REFERENCES rooms(id),
    max_marks  numeric(6,2) NOT NULL CHECK (max_marks > 0),
    pass_marks numeric(6,2) NOT NULL CHECK (pass_marks >= 0),
    components jsonb,  -- [{"code":"theory","name":"Theory","max":75},{"code":"practical","name":"Practical","max":25}]
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_exam_papers__pass CHECK (pass_marks <= max_marks),
    CONSTRAINT ck_exam_papers__times CHECK (end_time IS NULL OR start_time IS NULL OR end_time > start_time),
    CONSTRAINT ux_exam_papers__exam_class_subject UNIQUE (exam_id, class_id, subject_id)
);
CREATE INDEX ix_exam_papers__tenant_date ON exam_papers (tenant_id, date);
CREATE INDEX ix_exam_papers__class ON exam_papers (class_id);
CREATE INDEX ix_exam_papers__subject ON exam_papers (subject_id);
CREATE INDEX ix_exam_papers__room ON exam_papers (room_id);
SELECT setup_tenant_table('exam_papers');

CREATE TABLE paper_invigilators (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    exam_paper_id uuid NOT NULL REFERENCES exam_papers(id) ON DELETE CASCADE,
    employee_id   uuid NOT NULL REFERENCES employees(id),
    room_id       uuid REFERENCES rooms(id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_paper_invigilators__paper_employee UNIQUE (exam_paper_id, employee_id)
);
CREATE INDEX ix_paper_invigilators__employee ON paper_invigilators (tenant_id, employee_id);
CREATE INDEX ix_paper_invigilators__room ON paper_invigilators (room_id);
SELECT setup_tenant_table('paper_invigilators');

-- The marks of one paper for one section move through the workflow together (D035).
CREATE TABLE mark_sheets (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    exam_paper_id   uuid NOT NULL REFERENCES exam_papers(id) ON DELETE CASCADE,
    section_id      uuid NOT NULL REFERENCES sections(id),
    status          text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','submitted','approved')),
    submitted_by    uuid,
    submitted_at    timestamptz,
    approved_by     uuid,
    approved_at     timestamptz,
    returned_reason text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_mark_sheets__paper_section UNIQUE (exam_paper_id, section_id)
);
CREATE INDEX ix_mark_sheets__section ON mark_sheets (section_id);
SELECT setup_tenant_table('mark_sheets');

CREATE TABLE marks (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    exam_paper_id   uuid NOT NULL REFERENCES exam_papers(id) ON DELETE CASCADE,
    enrollment_id   uuid NOT NULL REFERENCES enrollments(id),
    marks_obtained  numeric(6,2) CHECK (marks_obtained >= 0),
    component_marks jsonb,  -- {"theory": 61.5, "practical": 20}
    grade           text,   -- grade-only subjects
    is_absent       boolean NOT NULL DEFAULT false,
    is_exempt       boolean NOT NULL DEFAULT false,
    remarks         text,
    entered_by      uuid,
    version         int NOT NULL DEFAULT 1,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_marks__flags CHECK (NOT (is_absent AND is_exempt)),
    CONSTRAINT ck_marks__blank_when_flagged CHECK (NOT (is_absent OR is_exempt) OR (marks_obtained IS NULL AND grade IS NULL)),
    CONSTRAINT ux_marks__paper_enrollment UNIQUE (exam_paper_id, enrollment_id)
);
CREATE INDEX ix_marks__enrollment ON marks (tenant_id, enrollment_id);
SELECT setup_tenant_table('marks');

INSERT INTO permissions (code, module, description) VALUES
    ('exams.exam.view', 'exams', 'View exams, date sheets and marks progress'),
    ('exams.exam.manage', 'exams', 'Create exams; edit date sheets, papers and invigilators'),
    ('exams.setup.manage', 'exams', 'Manage grading scales and assessment types'),
    ('exams.marks.enter', 'exams', 'Enter marks for the sections and subjects you teach'),
    ('exams.marks.approve', 'exams', 'Approve, return and correct any mark sheet')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, g.code
FROM roles r
JOIN (VALUES
    ('owner', 'exams.exam.view'), ('owner', 'exams.exam.manage'), ('owner', 'exams.setup.manage'),
    ('owner', 'exams.marks.enter'), ('owner', 'exams.marks.approve'),
    ('principal', 'exams.exam.view'), ('principal', 'exams.exam.manage'), ('principal', 'exams.setup.manage'),
    ('principal', 'exams.marks.enter'), ('principal', 'exams.marks.approve'),
    ('branch_admin', 'exams.exam.view'), ('branch_admin', 'exams.exam.manage'),
    ('branch_admin', 'exams.marks.enter'), ('branch_admin', 'exams.marks.approve'),
    ('teacher', 'exams.exam.view'), ('teacher', 'exams.marks.enter'),
    ('class_teacher', 'exams.exam.view'), ('class_teacher', 'exams.marks.enter')
) AS g(role_code, code) ON g.role_code = r.code
WHERE r.is_system
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'exams.%';
DELETE FROM permissions WHERE code LIKE 'exams.%';
DROP TABLE IF EXISTS marks;
DROP TABLE IF EXISTS mark_sheets;
DROP TABLE IF EXISTS paper_invigilators;
DROP TABLE IF EXISTS exam_papers;
DROP TABLE IF EXISTS exam_classes;
DROP TABLE IF EXISTS exams;
DROP TABLE IF EXISTS assessment_types;
DROP TABLE IF EXISTS grading_scale_bands;
DROP TABLE IF EXISTS grading_scales;
