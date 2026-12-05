-- +goose Up
-- 4.11a (D070): hostels, their rooms and beds, and students placed in a bed for a span of an academic year.
-- A room's fee is monthly and bills under the HOSTEL fee head (like transport, D062).

CREATE TABLE hostels (
    id                  uuid PRIMARY KEY,
    tenant_id           uuid NOT NULL REFERENCES tenants(id),
    branch_id           uuid NOT NULL REFERENCES branches(id),
    name                text NOT NULL,
    type                text NOT NULL CHECK (type IN ('boys','girls','mixed','staff')),
    warden_employee_id  uuid REFERENCES employees(id),
    phone               text,
    address             text,
    notes               text,
    archived_at         timestamptz,
    created_by          uuid REFERENCES users(id),
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_hostels__name ON hostels (tenant_id, branch_id, lower(name));
SELECT setup_tenant_table('hostels');

CREATE TABLE hostel_rooms (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    hostel_id   uuid NOT NULL REFERENCES hostels(id) ON DELETE CASCADE,
    floor       text NOT NULL,
    room_no     text NOT NULL,
    capacity    smallint NOT NULL CHECK (capacity BETWEEN 1 AND 30),
    fee_minor   bigint NOT NULL DEFAULT 0 CHECK (fee_minor >= 0),
    notes       text,
    archived_at timestamptz,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_hostel_rooms__no ON hostel_rooms (hostel_id, lower(room_no));
CREATE INDEX ix_hostel_rooms__tenant ON hostel_rooms (tenant_id, hostel_id);
SELECT setup_tenant_table('hostel_rooms');

CREATE TABLE hostel_allocations (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    branch_id         uuid NOT NULL REFERENCES branches(id),
    academic_year_id  uuid NOT NULL REFERENCES academic_years(id),
    student_id        uuid NOT NULL REFERENCES students(id),
    hostel_id         uuid NOT NULL REFERENCES hostels(id),
    room_id           uuid NOT NULL REFERENCES hostel_rooms(id),
    bed_no            smallint NOT NULL CHECK (bed_no >= 1),
    from_date         date NOT NULL,
    to_date           date,
    notes             text,
    created_by        uuid REFERENCES users(id),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_hostel_allocations__dates CHECK (to_date IS NULL OR to_date >= from_date)
);
CREATE INDEX ix_hostel_allocations__student ON hostel_allocations (tenant_id, student_id, academic_year_id);
CREATE INDEX ix_hostel_allocations__room ON hostel_allocations (tenant_id, room_id, from_date);
CREATE INDEX ix_hostel_allocations__year ON hostel_allocations (tenant_id, academic_year_id, hostel_id);
SELECT setup_tenant_table('hostel_allocations');

INSERT INTO permissions (code, module, description) VALUES
    ('hostel.view', 'hostel', 'See hostels, rooms and who stays where'),
    ('hostel.manage', 'hostel', 'Set up hostels and rooms'),
    ('hostel.allocate', 'hostel', 'Place students in hostel rooms and beds')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('hostel.view'), ('hostel.manage'), ('hostel.allocate')) AS p(code)
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'hostel.%';
DELETE FROM permissions WHERE code LIKE 'hostel.%';
DROP TABLE IF EXISTS hostel_allocations, hostel_rooms, hostels;
