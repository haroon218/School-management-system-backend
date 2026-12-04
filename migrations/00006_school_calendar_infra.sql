-- +goose Up
-- M02 part 2: calendar, weekly offs, infrastructure, departments & designations.

CREATE TABLE calendar_events (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid REFERENCES branches(id),          -- NULL = every branch
    academic_year_id uuid REFERENCES academic_years(id),
    type             text NOT NULL CHECK (type IN ('holiday','event','exam','ptm','vacation','other')),
    title            text NOT NULL,
    description      text,
    start_date       date NOT NULL,
    end_date         date NOT NULL,
    all_day          boolean NOT NULL DEFAULT true,
    audience         jsonb,
    is_working_day   boolean NOT NULL DEFAULT true,
    created_by       uuid,
    updated_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_calendar_events__dates CHECK (end_date >= start_date)
);
CREATE INDEX ix_calendar_events__tenant_dates ON calendar_events (tenant_id, start_date, end_date);
CREATE INDEX ix_calendar_events__branch ON calendar_events (branch_id);
CREATE INDEX ix_calendar_events__year ON calendar_events (academic_year_id);
SELECT setup_tenant_table('calendar_events');

CREATE TABLE weekly_offs (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    branch_id  uuid NOT NULL REFERENCES branches(id),
    weekday    smallint NOT NULL CHECK (weekday BETWEEN 0 AND 6),  -- 0 = Sunday (Go time.Weekday)
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_weekly_offs__branch_day UNIQUE (branch_id, weekday)
);
CREATE INDEX ix_weekly_offs__tenant ON weekly_offs (tenant_id);
SELECT setup_tenant_table('weekly_offs');

CREATE TABLE buildings (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    branch_id  uuid NOT NULL REFERENCES branches(id),
    name       text NOT NULL,
    floors     smallint CHECK (floors > 0),
    created_by uuid,
    updated_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    deleted_at timestamptz
);
CREATE UNIQUE INDEX ux_buildings__branch_name ON buildings (branch_id, lower(name)) WHERE deleted_at IS NULL;
CREATE INDEX ix_buildings__tenant ON buildings (tenant_id);
SELECT setup_tenant_table('buildings');

CREATE TABLE rooms (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    branch_id   uuid NOT NULL REFERENCES branches(id),
    building_id uuid REFERENCES buildings(id),
    name        text NOT NULL,
    code        text NOT NULL,
    type        text NOT NULL DEFAULT 'classroom' CHECK (type IN ('classroom','lab','hall','library','office','other')),
    capacity    int CHECK (capacity > 0),
    created_by  uuid,
    updated_by  uuid,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    deleted_at  timestamptz
);
CREATE UNIQUE INDEX ux_rooms__branch_code ON rooms (branch_id, code) WHERE deleted_at IS NULL;
CREATE INDEX ix_rooms__building ON rooms (building_id);
CREATE INDEX ix_rooms__tenant ON rooms (tenant_id);
SELECT setup_tenant_table('rooms');

CREATE TABLE departments (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    name             text NOT NULL,
    code             text NOT NULL,
    head_employee_id uuid,  -- FK added with employees (1.8)
    created_by       uuid,
    updated_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    deleted_at       timestamptz
);
CREATE UNIQUE INDEX ux_departments__tenant_code ON departments (tenant_id, code) WHERE deleted_at IS NULL;
SELECT setup_tenant_table('departments');

CREATE TABLE designations (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    name        text NOT NULL,
    code        text NOT NULL,
    is_teaching boolean NOT NULL DEFAULT false,
    created_by  uuid,
    updated_by  uuid,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    deleted_at  timestamptz
);
CREATE UNIQUE INDEX ux_designations__tenant_code ON designations (tenant_id, code) WHERE deleted_at IS NULL;
SELECT setup_tenant_table('designations');

-- +goose Down
DROP TABLE IF EXISTS designations;
DROP TABLE IF EXISTS departments;
DROP TABLE IF EXISTS rooms;
DROP TABLE IF EXISTS buildings;
DROP TABLE IF EXISTS weekly_offs;
DROP TABLE IF EXISTS calendar_events;
