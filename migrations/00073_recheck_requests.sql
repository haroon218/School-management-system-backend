-- +goose Up
-- E9 (D102): families ask for a recheck of a paper on a published result; the subject teacher (or an approver)
-- records the outcome; a changed mark is audited and the exam's results are recomputed in place.

ALTER TABLE exams
    ADD COLUMN recheck_until     date,                                  -- NULL: rechecks closed
    ADD COLUMN recheck_fee_minor bigint NOT NULL DEFAULT 0 CHECK (recheck_fee_minor BETWEEN 0 AND 100000000);

CREATE TABLE recheck_requests (
    id                 uuid PRIMARY KEY,
    tenant_id          uuid NOT NULL REFERENCES tenants(id),
    branch_id          uuid NOT NULL REFERENCES branches(id),
    exam_id            uuid NOT NULL REFERENCES exams(id) ON DELETE CASCADE,
    result_id          uuid NOT NULL REFERENCES results(id) ON DELETE CASCADE,
    exam_paper_id      uuid NOT NULL REFERENCES exam_papers(id) ON DELETE CASCADE,
    enrollment_id      uuid NOT NULL REFERENCES enrollments(id),
    section_id         uuid NOT NULL REFERENCES sections(id),
    requested_by       uuid NOT NULL,
    reason             text NOT NULL DEFAULT '' CHECK (length(reason) <= 500),
    status             text NOT NULL DEFAULT 'pending'
                       CHECK (status IN ('pending','in_review','changed','unchanged','rejected','cancelled')),
    -- the mark when asked, and after a change (numeric marks or a grade, by the paper's mode)
    marks_before       numeric(6,2),
    grade_before       text,
    marks_after        numeric(6,2),
    grade_after        text,
    outcome_note       text NOT NULL DEFAULT '' CHECK (length(outcome_note) <= 500),
    reviewed_by        uuid,
    reviewed_at        timestamptz,
    fee_minor          bigint NOT NULL DEFAULT 0,
    invoice_id         uuid,
    invoice_no         text NOT NULL DEFAULT '',
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);
-- one live request per paper of a result; a cancelled or rejected one can be asked again
CREATE UNIQUE INDEX ux_recheck_requests__live ON recheck_requests (result_id, exam_paper_id)
    WHERE status NOT IN ('cancelled','rejected');
CREATE INDEX ix_recheck_requests__exam ON recheck_requests (tenant_id, exam_id, status);
SELECT setup_tenant_table('recheck_requests');

-- +goose Down
DROP TABLE IF EXISTS recheck_requests;
ALTER TABLE exams DROP COLUMN IF EXISTS recheck_fee_minor, DROP COLUMN IF EXISTS recheck_until;
