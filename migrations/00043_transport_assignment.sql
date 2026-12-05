-- +goose Up
-- 4.4 (D062): students ride a route from a stop for a date range (the stop's monthly fee lands on their fee
-- invoices under the TRANSPORT head); boarding is marked per route, day and direction.

CREATE TABLE student_transport (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    branch_id         uuid NOT NULL REFERENCES branches(id),
    academic_year_id  uuid NOT NULL REFERENCES academic_years(id),
    student_id        uuid NOT NULL REFERENCES students(id),
    route_id          uuid NOT NULL REFERENCES transport_routes(id),
    route_stop_id     uuid NOT NULL REFERENCES route_stops(id),
    direction         text NOT NULL DEFAULT 'both' CHECK (direction IN ('both','pickup','drop')),
    from_date         date NOT NULL,
    to_date           date,
    created_by        uuid REFERENCES users(id),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CHECK (to_date IS NULL OR to_date >= from_date)
);
CREATE INDEX ix_student_transport__student ON student_transport (tenant_id, student_id, academic_year_id);
CREATE INDEX ix_student_transport__route ON student_transport (tenant_id, route_id, from_date);
CREATE INDEX ix_student_transport__stop ON student_transport (route_stop_id);
SELECT setup_tenant_table('student_transport');

CREATE TABLE vehicle_trips (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    branch_id   uuid NOT NULL REFERENCES branches(id),
    route_id    uuid NOT NULL REFERENCES transport_routes(id),
    vehicle_id  uuid REFERENCES vehicles(id),
    date        date NOT NULL,
    direction   text NOT NULL CHECK (direction IN ('pickup','drop')),
    marked_by   uuid REFERENCES users(id),
    marked_at   timestamptz NOT NULL DEFAULT now(),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_vehicle_trips__route_day ON vehicle_trips (tenant_id, route_id, date, direction);
SELECT setup_tenant_table('vehicle_trips');

CREATE TABLE trip_boardings (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    trip_id     uuid NOT NULL REFERENCES vehicle_trips(id) ON DELETE CASCADE,
    student_id  uuid NOT NULL REFERENCES students(id),
    status      text NOT NULL CHECK (status IN ('boarded','absent')),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_trip_boardings__student ON trip_boardings (trip_id, student_id);
CREATE INDEX ix_trip_boardings__student ON trip_boardings (tenant_id, student_id);
SELECT setup_tenant_table('trip_boardings');

INSERT INTO permissions (code, module, description) VALUES
    ('transport.assign', 'transport', 'Assign students to routes and stops'),
    ('transport.boarding.mark', 'transport', 'Mark who boarded the school transport')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('transport.assign'), ('transport.boarding.mark')) AS p(code)
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code IN ('transport.assign','transport.boarding.mark');
DELETE FROM permissions WHERE code IN ('transport.assign','transport.boarding.mark');
DROP TABLE IF EXISTS trip_boardings, vehicle_trips, student_transport;
