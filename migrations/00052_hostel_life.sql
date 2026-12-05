-- +goose Up
-- 4.11b (D071): hostel life — a weekly mess menu per hostel, a visitor log and out-passes
-- (staff issue them or families ask; approved → left → returned, guardians told at each step).

CREATE TABLE hostel_menu (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    hostel_id   uuid NOT NULL REFERENCES hostels(id) ON DELETE CASCADE,
    weekday     smallint NOT NULL CHECK (weekday BETWEEN 0 AND 6),
    meal        text NOT NULL CHECK (meal IN ('breakfast','lunch','snack','dinner')),
    items       text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_hostel_menu__slot ON hostel_menu (hostel_id, weekday, meal);
CREATE INDEX ix_hostel_menu__tenant ON hostel_menu (tenant_id, hostel_id);
SELECT setup_tenant_table('hostel_menu');

CREATE TABLE hostel_visitors (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    branch_id     uuid NOT NULL REFERENCES branches(id),
    hostel_id     uuid NOT NULL REFERENCES hostels(id),
    student_id    uuid REFERENCES students(id),
    visitor_name  text NOT NULL,
    relation      text,
    phone         text,
    id_no         text,
    purpose       text,
    in_at         timestamptz NOT NULL,
    out_at        timestamptz,
    logged_by     uuid REFERENCES users(id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_hostel_visitors__out CHECK (out_at IS NULL OR out_at >= in_at)
);
CREATE INDEX ix_hostel_visitors__hostel ON hostel_visitors (tenant_id, hostel_id, in_at DESC);
SELECT setup_tenant_table('hostel_visitors');

CREATE TABLE hostel_outpasses (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    branch_id       uuid NOT NULL REFERENCES branches(id),
    hostel_id       uuid NOT NULL REFERENCES hostels(id),
    student_id      uuid NOT NULL REFERENCES students(id),
    reason          text NOT NULL,
    out_at          timestamptz NOT NULL,
    expected_in_at  timestamptz NOT NULL,
    escort_name     text,
    status          text NOT NULL CHECK (status IN ('requested','approved','rejected','out','returned','cancelled')),
    requested_by    uuid REFERENCES users(id),
    by_family       boolean NOT NULL DEFAULT false,
    decided_by      uuid REFERENCES users(id),
    decided_at      timestamptz,
    decision_note   text,
    left_at         timestamptz,
    returned_at     timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_hostel_outpasses__span CHECK (expected_in_at > out_at)
);
CREATE INDEX ix_hostel_outpasses__hostel ON hostel_outpasses (tenant_id, hostel_id, out_at DESC);
CREATE INDEX ix_hostel_outpasses__student ON hostel_outpasses (tenant_id, student_id, out_at DESC);
SELECT setup_tenant_table('hostel_outpasses');

INSERT INTO permissions (code, module, description) VALUES
    ('hostel.visitor.log', 'hostel', 'Log hostel visitors in and out'),
    ('hostel.outpass.manage', 'hostel', 'Issue and approve out-passes and record leaving and returning')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('hostel.visitor.log'), ('hostel.outpass.manage')) AS p(code)
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code IN ('hostel.visitor.log','hostel.outpass.manage');
DELETE FROM permissions WHERE code IN ('hostel.visitor.log','hostel.outpass.manage');
DROP TABLE IF EXISTS hostel_outpasses, hostel_visitors, hostel_menu;
