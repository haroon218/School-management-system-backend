-- +goose Up
-- 4.6 (D064): complaints and grievances. Staff log them (or families raise them from the portal), triage them
-- (category, priority, assignee) and move them open → in_progress → resolved → closed; each step leaves a trail.
-- Internal notes stay with staff; the family sees the rest.

CREATE TABLE complaints (
    id                 uuid PRIMARY KEY,
    tenant_id          uuid NOT NULL REFERENCES tenants(id),
    branch_id          uuid NOT NULL REFERENCES branches(id),
    complaint_no       text NOT NULL,
    source             text NOT NULL CHECK (source IN ('walk_in','phone','email','letter','portal','staff')),
    raised_by_user_id  uuid REFERENCES users(id),
    raised_by_name     text NOT NULL,
    raised_by_phone    text,
    student_id         uuid REFERENCES students(id),
    category           text NOT NULL CHECK (category IN ('academic','fees','transport','facilities','staff','safety','other')),
    subject            text NOT NULL,
    description        text NOT NULL,
    priority           text NOT NULL DEFAULT 'normal' CHECK (priority IN ('low','normal','high','urgent')),
    status             text NOT NULL DEFAULT 'open' CHECK (status IN ('open','in_progress','resolved','closed')),
    assigned_to        uuid REFERENCES employees(id),
    resolution         text,
    resolved_at        timestamptz,
    closed_at          timestamptz,
    created_by         uuid REFERENCES users(id),
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_complaints__no ON complaints (tenant_id, complaint_no);
CREATE INDEX ix_complaints__status ON complaints (tenant_id, status, created_at DESC);
CREATE INDEX ix_complaints__raised_by ON complaints (tenant_id, raised_by_user_id);
CREATE INDEX ix_complaints__assigned ON complaints (tenant_id, assigned_to);
SELECT setup_tenant_table('complaints');

CREATE TABLE complaint_updates (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    complaint_id    uuid NOT NULL REFERENCES complaints(id) ON DELETE CASCADE,
    author_user_id  uuid REFERENCES users(id),
    author_name     text NOT NULL,
    from_status     text,
    to_status       text,
    note            text,
    internal        boolean NOT NULL DEFAULT false,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_complaint_updates__complaint ON complaint_updates (complaint_id, created_at);
SELECT setup_tenant_table('complaint_updates');

ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income','accession','gate_pass','complaint'));
INSERT INTO number_sequences (id, tenant_id, branch_id, kind, prefix, padding)
SELECT gen_random_uuid(), b.tenant_id, b.id, 'complaint', 'CMP-' || CASE WHEN b.is_main THEN '' ELSE b.code || '-' END, 5
FROM branches b
ON CONFLICT DO NOTHING;

INSERT INTO permissions (code, module, description) VALUES
    ('frontoffice.complaint.view', 'frontoffice', 'See complaints and grievances'),
    ('frontoffice.complaint.log', 'frontoffice', 'Record a complaint on someone''s behalf'),
    ('frontoffice.complaint.manage', 'frontoffice', 'Assign, work on and resolve complaints')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('frontoffice.complaint.view'), ('frontoffice.complaint.log'),
                                ('frontoffice.complaint.manage')) AS p(code)
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('frontoffice.complaint.view'), ('frontoffice.complaint.log')) AS p(code)
WHERE r.is_system AND r.code = 'receptionist'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'frontoffice.complaint.%';
DELETE FROM permissions WHERE code LIKE 'frontoffice.complaint.%';
DELETE FROM number_sequences WHERE kind = 'complaint';
ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income','accession','gate_pass'));
DROP TABLE IF EXISTS complaint_updates, complaints;
