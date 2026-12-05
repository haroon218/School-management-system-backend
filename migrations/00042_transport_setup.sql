-- +goose Up
-- 4.3 (D061): transport setup. Vehicles with document expiry dates, crew (drivers and conductors are employees),
-- routes per academic year with ordered stops (coordinates, pickup/drop times, the stop's transport fee).

CREATE TABLE transport_crew (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    employee_id      uuid NOT NULL REFERENCES employees(id),
    role             text NOT NULL CHECK (role IN ('driver','conductor')),
    license_no       text CHECK (length(license_no) <= 50),
    license_expiry   date,
    phone            text CHECK (length(phone) <= 30),
    notes            text CHECK (length(notes) <= 1000),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_transport_crew__employee ON transport_crew (tenant_id, employee_id);
SELECT setup_tenant_table('transport_crew');

CREATE TABLE vehicles (
    id                   uuid PRIMARY KEY,
    tenant_id            uuid NOT NULL REFERENCES tenants(id),
    branch_id            uuid NOT NULL REFERENCES branches(id),
    reg_no               text NOT NULL CHECK (length(reg_no) BETWEEN 1 AND 30),
    type                 text NOT NULL CHECK (type IN ('bus','van','coaster','car','other')),
    make_model           text CHECK (length(make_model) <= 100),
    capacity             int NOT NULL CHECK (capacity BETWEEN 1 AND 200),
    driver_id            uuid REFERENCES transport_crew(id),
    conductor_id         uuid REFERENCES transport_crew(id),
    insurance_expiry     date,
    fitness_expiry       date,
    permit_expiry        date,
    gps_device_id        text CHECK (length(gps_device_id) <= 100),
    status               text NOT NULL DEFAULT 'active' CHECK (status IN ('active','maintenance','retired')),
    notes                text CHECK (length(notes) <= 1000),
    created_by           uuid REFERENCES users(id),
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_vehicles__reg ON vehicles (tenant_id, upper(reg_no));
CREATE INDEX ix_vehicles__branch ON vehicles (tenant_id, branch_id);
SELECT setup_tenant_table('vehicles');

CREATE TABLE transport_routes (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    branch_id         uuid NOT NULL REFERENCES branches(id),
    academic_year_id  uuid NOT NULL REFERENCES academic_years(id),
    name              text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    code              text CHECK (length(code) <= 20),
    vehicle_id        uuid REFERENCES vehicles(id),
    status            text NOT NULL DEFAULT 'active' CHECK (status IN ('active','inactive')),
    notes             text CHECK (length(notes) <= 1000),
    created_by        uuid REFERENCES users(id),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_transport_routes__name ON transport_routes (tenant_id, academic_year_id, lower(name));
CREATE INDEX ix_transport_routes__vehicle ON transport_routes (tenant_id, vehicle_id) WHERE vehicle_id IS NOT NULL;
SELECT setup_tenant_table('transport_routes');

CREATE TABLE route_stops (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    route_id     uuid NOT NULL REFERENCES transport_routes(id) ON DELETE CASCADE,
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    landmark     text CHECK (length(landmark) <= 200),
    lat          numeric(9,6) CHECK (lat BETWEEN -90 AND 90),
    lng          numeric(9,6) CHECK (lng BETWEEN -180 AND 180),
    pickup_time  time,
    drop_time    time,
    fee_minor    bigint NOT NULL DEFAULT 0 CHECK (fee_minor >= 0),
    sort         int NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CHECK ((lat IS NULL) = (lng IS NULL))
);
CREATE INDEX ix_route_stops__route ON route_stops (tenant_id, route_id, sort);
SELECT setup_tenant_table('route_stops');

INSERT INTO permissions (code, module, description) VALUES
    ('transport.view', 'transport', 'See vehicles, crew, routes and stops'),
    ('transport.manage', 'transport', 'Set up vehicles, crew, routes and stops')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('transport.view'), ('transport.manage')) AS p(code)
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code IN ('transport.view','transport.manage');
DELETE FROM permissions WHERE code IN ('transport.view','transport.manage');
DROP TABLE IF EXISTS route_stops, transport_routes, vehicles, transport_crew;
