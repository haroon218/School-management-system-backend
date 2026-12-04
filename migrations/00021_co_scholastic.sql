-- +goose Up
-- M10 report cards (2.4 part 2): co-scholastic grades per student, per term (NULL term = the whole year).
CREATE TABLE co_scholastic_grades (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    enrollment_id uuid NOT NULL REFERENCES enrollments(id),
    term_id       uuid REFERENCES terms(id),
    area          text NOT NULL,
    grade         text NOT NULL,
    entered_by    uuid,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_co_scholastic_grades__enrollment_term_area UNIQUE NULLS NOT DISTINCT (enrollment_id, term_id, area)
);
CREATE INDEX ix_co_scholastic_grades__term ON co_scholastic_grades (term_id);
CREATE INDEX ix_co_scholastic_grades__tenant_enrollment ON co_scholastic_grades (tenant_id, enrollment_id);
SELECT setup_tenant_table('co_scholastic_grades');

-- +goose Down
DROP TABLE IF EXISTS co_scholastic_grades;
