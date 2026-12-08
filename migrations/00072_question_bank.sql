-- +goose Up
-- E8 (D101): a question bank (by subject, class level, chapter, topic, type and difficulty, with answers) and
-- question papers picked from it by a blueprint, printed with sections and an answer key.

CREATE TABLE questions (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants(id),
    subject_id     uuid NOT NULL REFERENCES subjects(id),
    class_level_id uuid REFERENCES class_levels(id) ON DELETE SET NULL,  -- NULL: any class level
    chapter        text NOT NULL DEFAULT '' CHECK (length(chapter) <= 80),
    topic          text NOT NULL DEFAULT '' CHECK (length(topic) <= 80),
    type           text NOT NULL CHECK (type IN ('mcq','true_false','short','long','fill_blank')),
    difficulty     text NOT NULL CHECK (difficulty IN ('easy','medium','hard')),
    marks          numeric(5,2) NOT NULL CHECK (marks > 0 AND marks <= 100),
    body           text NOT NULL CHECK (length(btrim(body)) BETWEEN 1 AND 4000),
    -- mcq only: [{"text": "...", "correct": true}]
    options        jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(options) = 'array'),
    answer         text NOT NULL DEFAULT '' CHECK (length(answer) <= 4000),  -- model answer / explanation
    status         text NOT NULL DEFAULT 'active' CHECK (status IN ('active','archived')),
    created_by     uuid,
    updated_by     uuid,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_questions__subject ON questions (tenant_id, subject_id, status);
SELECT setup_tenant_table('questions');

CREATE TABLE question_papers (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    name             text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 120),
    subject_id       uuid NOT NULL REFERENCES subjects(id),
    class_level_id   uuid REFERENCES class_levels(id) ON DELETE SET NULL,
    duration_minutes int NOT NULL DEFAULT 0 CHECK (duration_minutes BETWEEN 0 AND 600),
    instructions     text NOT NULL DEFAULT '' CHECK (length(instructions) <= 1000),
    -- [{"title": "...", "instructions": "...", "question_ids": ["uuid", ...]}]
    sections         jsonb NOT NULL CHECK (jsonb_typeof(sections) = 'array'),
    -- the rules the paper was generated from, kept to regenerate it
    blueprint        jsonb NOT NULL DEFAULT '[]',
    total_marks      numeric(7,2) NOT NULL DEFAULT 0,
    -- a final paper keeps a copy of its questions so later edits to the bank do not change it
    snapshot         jsonb,
    status           text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','final')),
    created_by       uuid,
    updated_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_question_papers__tenant ON question_papers (tenant_id, created_at DESC);
SELECT setup_tenant_table('question_papers');

INSERT INTO permissions (code, module, description) VALUES
    ('exams.questions.manage', 'exams', 'Keep the question bank and build question papers')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'exams.questions.manage' FROM roles r
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin','teacher','class_teacher')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code = 'exams.questions.manage';
DELETE FROM permissions WHERE code = 'exams.questions.manage';
DROP TABLE IF EXISTS question_papers;
DROP TABLE IF EXISTS questions;
