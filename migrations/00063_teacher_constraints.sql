-- +goose Up
-- 5.12 Timetable constraints and auto-generation (M09, D088): a teacher's maximum periods per day and the
-- periods they can't teach become hard rules, checked like clashes.

CREATE TABLE teacher_constraints (
    id                  uuid PRIMARY KEY,
    tenant_id           uuid NOT NULL REFERENCES tenants(id),
    employee_id         uuid NOT NULL REFERENCES employees(id),
    max_periods_per_day smallint CHECK (max_periods_per_day BETWEEN 1 AND 20),
    note                text CHECK (length(note) <= 200),
    updated_by          uuid,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_teacher_constraints__employee UNIQUE (employee_id)
);
SELECT setup_tenant_table('teacher_constraints');

-- Periods a teacher can't teach (part-timers, standing duties), by weekday and bell-schedule period.
CREATE TABLE teacher_unavailable_periods (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    employee_id uuid NOT NULL REFERENCES employees(id),
    weekday     smallint NOT NULL CHECK (weekday BETWEEN 0 AND 6),
    period_id   uuid NOT NULL REFERENCES periods(id) ON DELETE CASCADE,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_teacher_unavailable_periods UNIQUE (employee_id, weekday, period_id)
);
CREATE INDEX ix_teacher_unavailable_periods__period ON teacher_unavailable_periods (period_id);
SELECT setup_tenant_table('teacher_unavailable_periods');

-- +goose Down
DROP TABLE IF EXISTS teacher_unavailable_periods;
DROP TABLE IF EXISTS teacher_constraints;
