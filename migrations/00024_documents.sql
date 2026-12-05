-- +goose Up
-- M22 Documents & certificates (2.7, D040): certificate templates and the issued-certificate register.

CREATE TABLE document_templates (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    type        text NOT NULL CHECK (type IN ('bonafide','character','leaving','custom')),
    name        text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    title       text NOT NULL CHECK (length(title) BETWEEN 1 AND 200), -- heading printed on the certificate
    body        text NOT NULL CHECK (length(body) BETWEEN 1 AND 10000), -- plain text with {{variables}}
    signatory   text NOT NULL DEFAULT 'Principal' CHECK (length(signatory) <= 80),
    page_size   text NOT NULL DEFAULT 'A4' CHECK (page_size IN ('A4','A5','Letter')),
    orientation text NOT NULL DEFAULT 'portrait' CHECK (orientation IN ('portrait','landscape')),
    is_active   boolean NOT NULL DEFAULT true,
    created_by  uuid REFERENCES users(id),
    updated_by  uuid REFERENCES users(id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_document_templates__name ON document_templates (tenant_id, lower(name));
SELECT setup_tenant_table('document_templates');

-- Issued certificates are immutable snapshots: the rendered page is stored, so later template or
-- student edits never change a certificate already handed out.
CREATE TABLE issued_documents (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    branch_id         uuid NOT NULL REFERENCES branches(id),
    template_id       uuid REFERENCES document_templates(id) ON DELETE SET NULL,
    type              text NOT NULL,
    title             text NOT NULL,
    serial_no         text NOT NULL,
    subject_type      text NOT NULL DEFAULT 'student' CHECK (subject_type IN ('student')),
    subject_id        uuid NOT NULL REFERENCES students(id),
    subject_name      text NOT NULL,
    subject_ref       text NOT NULL DEFAULT '', -- admission number
    vars              jsonb NOT NULL DEFAULT '{}',
    html              text NOT NULL,
    verification_code text NOT NULL,
    issued_by         uuid REFERENCES users(id),
    issued_at         timestamptz NOT NULL,
    revoked_at        timestamptz,
    revoked_by        uuid REFERENCES users(id),
    revoke_reason     text,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_issued_documents__serial UNIQUE (tenant_id, serial_no),
    CONSTRAINT ux_issued_documents__code UNIQUE (tenant_id, verification_code)
);
SELECT setup_tenant_table('issued_documents');
CREATE INDEX ix_issued_documents__list ON issued_documents (tenant_id, issued_at DESC, id DESC);
CREATE INDEX ix_issued_documents__subject ON issued_documents (tenant_id, subject_id, issued_at DESC);

INSERT INTO permissions (code, module, description) VALUES
    ('documents.template.manage', 'documents', 'Design certificate templates'),
    ('documents.certificate.view', 'documents', 'View the issued-certificate register and download certificates'),
    ('documents.certificate.issue', 'documents', 'Issue certificates to students'),
    ('documents.certificate.revoke', 'documents', 'Revoke issued certificates')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, g.code
FROM roles r
JOIN (VALUES
    ('owner', 'documents.template.manage'), ('owner', 'documents.certificate.view'),
    ('owner', 'documents.certificate.issue'), ('owner', 'documents.certificate.revoke'),
    ('principal', 'documents.template.manage'), ('principal', 'documents.certificate.view'),
    ('principal', 'documents.certificate.issue'), ('principal', 'documents.certificate.revoke'),
    ('branch_admin', 'documents.certificate.view'), ('branch_admin', 'documents.certificate.issue'),
    ('receptionist', 'documents.certificate.view'), ('receptionist', 'documents.certificate.issue')
) AS g(role_code, code) ON g.role_code = r.code
WHERE r.is_system
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'documents.%';
DELETE FROM permissions WHERE code LIKE 'documents.%';
DROP TABLE IF EXISTS issued_documents, document_templates;
