-- +goose Up
-- 4.5 (D063): front office — visitor log, student gate passes checked against the guardians allowed to pick
-- up, postal dispatch/receive and phone call logs. Gate passes are numbered per branch (GP-).

CREATE TABLE visitors (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants(id),
    branch_id      uuid NOT NULL REFERENCES branches(id),
    name           text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    phone          text,
    purpose        text NOT NULL CHECK (purpose IN ('meeting','parent','admission','delivery','vendor','interview','official','other')),
    purpose_note   text,
    to_meet        text,
    employee_id    uuid REFERENCES employees(id),
    id_proof       text,
    people         smallint NOT NULL DEFAULT 1 CHECK (people BETWEEN 1 AND 50),
    badge_no       text,
    photo_file_id  uuid REFERENCES files(id),
    in_at          timestamptz NOT NULL,
    out_at         timestamptz,
    notes          text,
    created_by     uuid REFERENCES users(id),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CHECK (out_at IS NULL OR out_at >= in_at)
);
CREATE INDEX ix_visitors__in ON visitors (tenant_id, branch_id, in_at DESC);
CREATE INDEX ix_visitors__inside ON visitors (tenant_id, branch_id) WHERE out_at IS NULL;
SELECT setup_tenant_table('visitors');

CREATE TABLE gate_passes (
    id                 uuid PRIMARY KEY,
    tenant_id          uuid NOT NULL REFERENCES tenants(id),
    branch_id          uuid NOT NULL REFERENCES branches(id),
    pass_no            text NOT NULL,
    student_id         uuid NOT NULL REFERENCES students(id),
    guardian_id        uuid REFERENCES guardians(id),
    picked_by_name     text NOT NULL CHECK (length(picked_by_name) BETWEEN 1 AND 100),
    picked_by_relation text NOT NULL,
    picked_by_phone    text,
    picked_by_id_no    text,
    authorised         boolean NOT NULL,
    override_reason    text,
    reason             text NOT NULL CHECK (length(reason) BETWEEN 1 AND 500),
    out_at             timestamptz NOT NULL,
    returned_at        timestamptz,
    issued_by          uuid REFERENCES users(id),
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CHECK (authorised OR override_reason IS NOT NULL),
    CHECK (returned_at IS NULL OR returned_at >= out_at)
);
CREATE UNIQUE INDEX ux_gate_passes__no ON gate_passes (tenant_id, pass_no);
CREATE INDEX ix_gate_passes__out ON gate_passes (tenant_id, branch_id, out_at DESC);
CREATE INDEX ix_gate_passes__student ON gate_passes (tenant_id, student_id, out_at DESC);
SELECT setup_tenant_table('gate_passes');

CREATE TABLE postal_logs (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    branch_id       uuid NOT NULL REFERENCES branches(id),
    direction       text NOT NULL CHECK (direction IN ('in','out')),
    date            date NOT NULL,
    party           text NOT NULL CHECK (length(party) BETWEEN 1 AND 200),
    address         text,
    kind            text NOT NULL DEFAULT 'letter' CHECK (kind IN ('letter','parcel','document','cheque','other')),
    courier         text,
    reference_no    text,
    subject         text,
    internal_party  text,
    handed_over_at  timestamptz,
    handed_over_to  text,
    notes           text,
    created_by      uuid REFERENCES users(id),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_postal_logs__date ON postal_logs (tenant_id, branch_id, date DESC);
SELECT setup_tenant_table('postal_logs');

CREATE TABLE call_logs (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    branch_id         uuid NOT NULL REFERENCES branches(id),
    direction         text NOT NULL CHECK (direction IN ('in','out')),
    called_at         timestamptz NOT NULL,
    name              text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    phone             text,
    purpose           text NOT NULL CHECK (purpose IN ('enquiry','parent','complaint','vendor','official','other')),
    notes             text,
    duration_minutes  smallint CHECK (duration_minutes BETWEEN 0 AND 600),
    follow_up_on      date,
    followed_up_at    timestamptz,
    created_by        uuid REFERENCES users(id),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_call_logs__at ON call_logs (tenant_id, branch_id, called_at DESC);
CREATE INDEX ix_call_logs__follow_up ON call_logs (tenant_id, branch_id, follow_up_on) WHERE follow_up_on IS NOT NULL AND followed_up_at IS NULL;
SELECT setup_tenant_table('call_logs');

-- Gate pass numbers (GP-), one sequence per branch.
ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income','accession','gate_pass'));
INSERT INTO number_sequences (id, tenant_id, branch_id, kind, prefix, padding)
SELECT gen_random_uuid(), b.tenant_id, b.id, 'gate_pass', 'GP-' || CASE WHEN b.is_main THEN '' ELSE b.code || '-' END, 5
FROM branches b
ON CONFLICT DO NOTHING;

INSERT INTO permissions (code, module, description) VALUES
    ('frontoffice.view', 'frontoffice', 'See the visitor, gate pass, postal and call logs'),
    ('frontoffice.manage', 'frontoffice', 'Record visitors, post and calls'),
    ('frontoffice.gatepass.issue', 'frontoffice', 'Let students leave early with a guardian allowed to pick them up'),
    ('frontoffice.gatepass.override', 'frontoffice', 'Let a student leave with someone not on their pick-up list (with a reason)')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('frontoffice.view'), ('frontoffice.manage'), ('frontoffice.gatepass.issue'),
                                ('frontoffice.gatepass.override')) AS p(code)
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('frontoffice.view'), ('frontoffice.manage'), ('frontoffice.gatepass.issue')) AS p(code)
WHERE r.is_system AND r.code = 'receptionist'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'frontoffice.%';
DELETE FROM permissions WHERE code LIKE 'frontoffice.%';
DELETE FROM number_sequences WHERE kind = 'gate_pass';
ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income','accession'));
DROP TABLE IF EXISTS call_logs, postal_logs, gate_passes, visitors;
