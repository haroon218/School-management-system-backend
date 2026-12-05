-- +goose Up
-- 3.11 (D057): study materials per class subject, and online quizzes per section subject that families take
-- for their child through the guardian portal, auto-graded.

CREATE TABLE study_materials (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid NOT NULL REFERENCES branches(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    class_id         uuid NOT NULL REFERENCES classes(id),
    subject_id       uuid NOT NULL REFERENCES subjects(id),
    title            text NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    description      text CHECK (length(description) <= 2000),
    kind             text NOT NULL CHECK (kind IN ('file','link','note')),
    file_id          uuid REFERENCES files(id),
    url              text CHECK (length(url) <= 2000),
    body             text CHECK (length(body) <= 20000),
    published        boolean NOT NULL DEFAULT false,
    created_by       uuid REFERENCES users(id),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CHECK ((kind = 'file') = (file_id IS NOT NULL)),
    CHECK ((kind = 'link') = (url IS NOT NULL)),
    CHECK ((kind = 'note') = (body IS NOT NULL))
);
CREATE INDEX ix_study_materials__class ON study_materials (tenant_id, class_id, subject_id, created_at DESC, id DESC);
CREATE INDEX ix_study_materials__created ON study_materials (tenant_id, created_at DESC, id DESC);
SELECT setup_tenant_table('study_materials');

CREATE TABLE quizzes (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid NOT NULL REFERENCES branches(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    section_id       uuid NOT NULL REFERENCES sections(id),
    subject_id       uuid NOT NULL REFERENCES subjects(id),
    title            text NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    instructions     text CHECK (length(instructions) <= 2000),
    opens_at         timestamptz NOT NULL,
    closes_at        timestamptz NOT NULL,
    duration_min     smallint CHECK (duration_min BETWEEN 1 AND 300),
    max_attempts     smallint NOT NULL DEFAULT 1 CHECK (max_attempts BETWEEN 1 AND 10),
    shuffle          boolean NOT NULL DEFAULT false,
    status           text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','published')),
    published_at     timestamptz,
    total_marks      smallint NOT NULL DEFAULT 0,
    created_by       uuid REFERENCES users(id),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CHECK (closes_at > opens_at)
);
CREATE INDEX ix_quizzes__section ON quizzes (tenant_id, section_id, opens_at DESC, id DESC);
CREATE INDEX ix_quizzes__opens ON quizzes (tenant_id, opens_at DESC, id DESC);
SELECT setup_tenant_table('quizzes');

CREATE TABLE quiz_questions (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    quiz_id    uuid NOT NULL REFERENCES quizzes(id) ON DELETE CASCADE,
    sort       smallint NOT NULL,
    kind       text NOT NULL CHECK (kind IN ('mcq','multi','true_false','short')),
    prompt     text NOT NULL CHECK (length(prompt) BETWEEN 1 AND 2000),
    options    jsonb NOT NULL DEFAULT '[]',
    answer     jsonb NOT NULL,
    marks      smallint NOT NULL CHECK (marks BETWEEN 1 AND 100),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_quiz_questions__sort UNIQUE (quiz_id, sort)
);
SELECT setup_tenant_table('quiz_questions');

CREATE TABLE quiz_attempts (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    quiz_id      uuid NOT NULL REFERENCES quizzes(id) ON DELETE CASCADE,
    student_id   uuid NOT NULL REFERENCES students(id),
    attempt_no   smallint NOT NULL,
    started_by   uuid REFERENCES users(id),
    started_at   timestamptz NOT NULL,
    deadline_at  timestamptz NOT NULL,
    submitted_at timestamptz,
    answers      jsonb NOT NULL DEFAULT '{}',
    score        smallint,
    question_order uuid[] NOT NULL DEFAULT '{}',
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_quiz_attempts__no UNIQUE (quiz_id, student_id, attempt_no)
);
CREATE INDEX ix_quiz_attempts__student ON quiz_attempts (tenant_id, student_id);
SELECT setup_tenant_table('quiz_attempts');

INSERT INTO permissions (code, module, description) VALUES
    ('learning.content.view', 'learning', 'View all study materials, quizzes and quiz results'),
    ('learning.content.assign', 'learning', 'Add study materials and quizzes for the classes and subjects you teach'),
    ('learning.content.manage', 'learning', 'Add study materials and quizzes for any class')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r
CROSS JOIN (VALUES ('learning.content.view'), ('learning.content.assign'), ('learning.content.manage')) AS p(code)
WHERE r.is_system AND (r.code IN ('owner','principal','branch_admin')
                       OR (r.code IN ('teacher','class_teacher') AND p.code = 'learning.content.assign'))
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'learning.content.%';
DELETE FROM permissions WHERE code LIKE 'learning.content.%';
DROP TABLE IF EXISTS quiz_attempts, quiz_questions, quizzes, study_materials;
