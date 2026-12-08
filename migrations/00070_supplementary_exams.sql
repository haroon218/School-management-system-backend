-- +goose Up
-- E5 (D098): supplementary (compartment) and improvement exams linked to an earlier exam, with their candidates.

ALTER TABLE exams
    ADD COLUMN kind           text NOT NULL DEFAULT 'regular' CHECK (kind IN ('regular', 'supplementary', 'improvement')),
    ADD COLUMN parent_exam_id uuid REFERENCES exams(id),
    ADD CONSTRAINT ck_exams__parent CHECK ((kind = 'regular') = (parent_exam_id IS NULL));
CREATE INDEX ix_exams__parent ON exams (parent_exam_id) WHERE parent_exam_id IS NOT NULL;

-- Who sits a supplementary or improvement exam, and in which subjects.
CREATE TABLE exam_candidates (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    exam_id       uuid NOT NULL REFERENCES exams(id) ON DELETE CASCADE,
    enrollment_id uuid NOT NULL REFERENCES enrollments(id),
    subject_ids   uuid[] NOT NULL CHECK (cardinality(subject_ids) BETWEEN 1 AND 30),
    source        text NOT NULL CHECK (source IN ('compartment', 'manual')),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_exam_candidates__exam_enrollment UNIQUE (exam_id, enrollment_id)
);
CREATE INDEX ix_exam_candidates__tenant_exam ON exam_candidates (tenant_id, exam_id);
CREATE INDEX ix_exam_candidates__enrollment ON exam_candidates (enrollment_id);
SELECT setup_tenant_table('exam_candidates');

-- +goose Down
DROP TABLE IF EXISTS exam_candidates;
ALTER TABLE exams DROP CONSTRAINT IF EXISTS ck_exams__parent, DROP COLUMN IF EXISTS parent_exam_id, DROP COLUMN IF EXISTS kind;
