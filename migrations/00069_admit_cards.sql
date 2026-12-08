-- +goose Up
-- E4 (D097): admit cards: printed instructions per exam, a verification code per student and card, and releases
-- that let a fee defaulter's card through.

ALTER TABLE exams ADD COLUMN admit_instructions text NOT NULL DEFAULT ''
    CHECK (length(admit_instructions) <= 2000);

CREATE TABLE admit_cards (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    exam_id         uuid NOT NULL REFERENCES exams(id) ON DELETE CASCADE,
    enrollment_id   uuid NOT NULL REFERENCES enrollments(id),
    code            text NOT NULL CHECK (length(code) = 10),
    released_at     timestamptz,           -- set: issued despite overdue fees
    released_by     uuid REFERENCES users(id),
    released_reason text CHECK (released_reason IS NULL OR length(released_reason) <= 300),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_admit_cards__exam_enrollment UNIQUE (exam_id, enrollment_id),
    CONSTRAINT ux_admit_cards__tenant_code UNIQUE (tenant_id, code)
);
CREATE INDEX ix_admit_cards__tenant_exam ON admit_cards (tenant_id, exam_id);
CREATE INDEX ix_admit_cards__enrollment ON admit_cards (enrollment_id);
SELECT setup_tenant_table('admit_cards');

-- +goose Down
DROP TABLE IF EXISTS admit_cards;
ALTER TABLE exams DROP COLUMN IF EXISTS admit_instructions;
