-- +goose Up
-- Applicant documents (birth certificate, previous school records, ...) that follow the child into
-- student_documents on enrolment (D045). Files stay in `files`; these rows say what each one is.
CREATE TABLE application_documents (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    application_id  uuid NOT NULL REFERENCES admission_applications(id) ON DELETE CASCADE,
    type            text NOT NULL,
    file_id         uuid NOT NULL REFERENCES files(id),
    created_by      uuid,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_application_documents__application ON application_documents (tenant_id, application_id);
CREATE UNIQUE INDEX ux_application_documents__file ON application_documents (file_id);
SELECT setup_tenant_table('application_documents');

-- A file is one student document (the table had no endpoints before, so it is empty).
CREATE UNIQUE INDEX ux_student_documents__file ON student_documents (file_id);

-- +goose Down
DROP INDEX IF EXISTS ux_student_documents__file;
DROP TABLE IF EXISTS application_documents;
