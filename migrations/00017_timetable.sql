-- +goose Up
-- M09 timetable: bell schedules (periods per weekday set), versioned section timetables (draft → published →
-- archived) with day × period slots, and day-level substitutions. Teacher constraints and auto-generation later.

CREATE TABLE bell_schedules (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid NOT NULL REFERENCES branches(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    name             text NOT NULL,
    weekdays         smallint[] NOT NULL,  -- 0 = Sunday (Go time.Weekday); one schedule per weekday (service check)
    created_by       uuid,
    updated_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_bell_schedules__branch_year_name ON bell_schedules (branch_id, academic_year_id, lower(name));
CREATE INDEX ix_bell_schedules__tenant_year ON bell_schedules (tenant_id, academic_year_id);
SELECT setup_tenant_table('bell_schedules');

CREATE TABLE periods (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    bell_schedule_id uuid NOT NULL REFERENCES bell_schedules(id) ON DELETE CASCADE,
    name             text NOT NULL,
    start_time       time NOT NULL,
    end_time         time NOT NULL,
    is_break         boolean NOT NULL DEFAULT false,
    sort             int NOT NULL DEFAULT 0,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_periods__times CHECK (end_time > start_time)
);
CREATE INDEX ix_periods__schedule ON periods (bell_schedule_id);
SELECT setup_tenant_table('periods');

CREATE TABLE timetables (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid NOT NULL REFERENCES branches(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    section_id       uuid NOT NULL REFERENCES sections(id) ON DELETE CASCADE,
    version          int NOT NULL,
    status           text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','published','archived')),
    effective_from   date,
    published_at     timestamptz,
    published_by     uuid,
    created_by       uuid,
    updated_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_timetables__section_version UNIQUE (section_id, version),
    CONSTRAINT ck_timetables__published CHECK (status = 'draft' OR (effective_from IS NOT NULL AND published_at IS NOT NULL))
);
CREATE UNIQUE INDEX ux_timetables__one_draft ON timetables (section_id) WHERE status = 'draft';
CREATE UNIQUE INDEX ux_timetables__one_published ON timetables (section_id) WHERE status = 'published';
CREATE INDEX ix_timetables__tenant_branch ON timetables (tenant_id, branch_id, status);
SELECT setup_tenant_table('timetables');

CREATE TABLE timetable_slots (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    timetable_id uuid NOT NULL REFERENCES timetables(id) ON DELETE CASCADE,
    weekday      smallint NOT NULL CHECK (weekday BETWEEN 0 AND 6),
    period_id    uuid NOT NULL REFERENCES periods(id),
    subject_id   uuid REFERENCES subjects(id),
    employee_id  uuid REFERENCES employees(id),
    room_id      uuid REFERENCES rooms(id),
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_timetable_slots__day_period UNIQUE (timetable_id, weekday, period_id)
);
CREATE INDEX ix_timetable_slots__employee ON timetable_slots (tenant_id, employee_id, weekday);
CREATE INDEX ix_timetable_slots__room ON timetable_slots (tenant_id, room_id, weekday);
CREATE INDEX ix_timetable_slots__period ON timetable_slots (period_id);
SELECT setup_tenant_table('timetable_slots');

CREATE TABLE substitutions (
    id                     uuid PRIMARY KEY,
    tenant_id              uuid NOT NULL REFERENCES tenants(id),
    branch_id              uuid NOT NULL REFERENCES branches(id),
    date                   date NOT NULL,
    timetable_slot_id      uuid NOT NULL REFERENCES timetable_slots(id),
    original_employee_id   uuid REFERENCES employees(id),
    substitute_employee_id uuid NOT NULL REFERENCES employees(id),
    reason                 text,
    created_by             uuid,
    created_at             timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_substitutions__slot_date UNIQUE (timetable_slot_id, date)
);
CREATE INDEX ix_substitutions__branch_date ON substitutions (tenant_id, branch_id, date);
CREATE INDEX ix_substitutions__substitute ON substitutions (substitute_employee_id, date);
SELECT setup_tenant_table('substitutions');

ALTER TABLE attendance_sessions
    ADD CONSTRAINT fk_attendance_sessions__period FOREIGN KEY (period_id) REFERENCES periods(id);
CREATE INDEX ix_attendance_sessions__period ON attendance_sessions (period_id);

INSERT INTO permissions (code, module, description) VALUES
    ('timetable.timetable.view', 'timetable', 'View bell schedules and section, teacher and room timetables'),
    ('timetable.timetable.manage', 'timetable', 'Manage bell schedules; edit and publish timetables'),
    ('timetable.substitution.manage', 'timetable', 'Arrange substitute teachers')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, g.code
FROM roles r
JOIN (VALUES
    ('owner', 'timetable.timetable.view'), ('owner', 'timetable.timetable.manage'), ('owner', 'timetable.substitution.manage'),
    ('principal', 'timetable.timetable.view'), ('principal', 'timetable.timetable.manage'), ('principal', 'timetable.substitution.manage'),
    ('branch_admin', 'timetable.timetable.view'), ('branch_admin', 'timetable.timetable.manage'), ('branch_admin', 'timetable.substitution.manage'),
    ('teacher', 'timetable.timetable.view'), ('class_teacher', 'timetable.timetable.view')
) AS g(role_code, code) ON g.role_code = r.code
WHERE r.is_system
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'timetable.%';
DELETE FROM permissions WHERE code LIKE 'timetable.%';
DROP INDEX IF EXISTS ix_attendance_sessions__period;
ALTER TABLE attendance_sessions DROP CONSTRAINT IF EXISTS fk_attendance_sessions__period;
DROP TABLE IF EXISTS substitutions;
DROP TABLE IF EXISTS timetable_slots;
DROP TABLE IF EXISTS timetables;
DROP TABLE IF EXISTS periods;
DROP TABLE IF EXISTS bell_schedules;
