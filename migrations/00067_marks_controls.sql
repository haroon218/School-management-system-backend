-- +goose Up
-- E2 mark entry controls (D095): a marks deadline per exam, unlock requests on sheets, and paper moderation.

ALTER TABLE exams ADD COLUMN marks_due_on date;

-- A teacher asks for a submitted or approved sheet to be reopened; an approver grants it (sheet back to draft)
-- or declines it with a note. One open request per sheet.
ALTER TABLE mark_sheets
    ADD COLUMN unlock_requested_by uuid,
    ADD COLUMN unlock_requested_at timestamptz,
    ADD COLUMN unlock_reason       text,
    ADD COLUMN unlock_declined     text;

-- Moderation: marks added to (or scaled on) every student who sat a paper, capped, with the previous marks kept
-- so the latest moderation can be undone.
CREATE TABLE paper_moderations (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants(id),
    exam_paper_id  uuid NOT NULL REFERENCES exam_papers(id) ON DELETE CASCADE,
    section_id     uuid REFERENCES sections(id),            -- NULL = every section
    component      text,                                    -- a component code, or NULL for the total
    method         text NOT NULL CHECK (method IN ('add', 'scale')),
    value          numeric(8,4) NOT NULL,                   -- marks to add, or a factor (1.10 = +10 %)
    cap            numeric(6,2),                            -- no moderated mark goes above this (NULL = the maximum)
    only_below     numeric(6,2),                            -- only marks below this change (NULL = everyone)
    reason         text NOT NULL,
    affected       int NOT NULL DEFAULT 0,
    previous       jsonb NOT NULL DEFAULT '{}'::jsonb,      -- {mark_id: {"m": marks_x100, "c": component_marks}}
    undone_at      timestamptz,
    applied_by     uuid,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_paper_moderations__paper ON paper_moderations (exam_paper_id, created_at);
SELECT setup_tenant_table('paper_moderations');

-- +goose Down
DROP TABLE IF EXISTS paper_moderations;
ALTER TABLE mark_sheets DROP COLUMN IF EXISTS unlock_requested_by, DROP COLUMN IF EXISTS unlock_requested_at,
    DROP COLUMN IF EXISTS unlock_reason, DROP COLUMN IF EXISTS unlock_declined;
ALTER TABLE exams DROP COLUMN IF EXISTS marks_due_on;
