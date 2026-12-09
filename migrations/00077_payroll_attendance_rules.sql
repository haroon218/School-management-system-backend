-- +goose Up
-- P2 (D106): attendance rules into pay. Staff marks gain early leaving and overtime minutes; one rule set per school
-- turns late marks and early leaving into docked half days and overtime minutes into pay.

ALTER TABLE staff_attendance
    ADD COLUMN early_leave      boolean NOT NULL DEFAULT false,
    ADD COLUMN overtime_minutes int NOT NULL DEFAULT 0 CHECK (overtime_minutes BETWEEN 0 AND 960);

CREATE TABLE payroll_attendance_rules (
    id                     uuid PRIMARY KEY,
    tenant_id              uuid NOT NULL REFERENCES tenants(id),
    late_count             smallint NOT NULL DEFAULT 0 CHECK (late_count BETWEEN 0 AND 31),   -- 0 = lates not docked
    late_halves            smallint NOT NULL DEFAULT 1 CHECK (late_halves IN (1, 2)),
    early_count            smallint NOT NULL DEFAULT 0 CHECK (early_count BETWEEN 0 AND 31),
    early_halves           smallint NOT NULL DEFAULT 1 CHECK (early_halves IN (1, 2)),
    overtime_basis         text NOT NULL DEFAULT 'off' CHECK (overtime_basis IN ('off', 'gross', 'component', 'hourly')),
    overtime_component_id  uuid REFERENCES salary_components(id),
    overtime_hourly_minor  bigint CHECK (overtime_hourly_minor > 0),
    overtime_multiplier_bp int NOT NULL DEFAULT 15000 CHECK (overtime_multiplier_bp BETWEEN 10000 AND 40000),
    work_minutes           int NOT NULL DEFAULT 480 CHECK (work_minutes BETWEEN 60 AND 960),
    overtime_taxable       boolean NOT NULL DEFAULT true,
    updated_by             uuid,
    created_at             timestamptz NOT NULL DEFAULT now(),
    updated_at             timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_payroll_attendance_rules__tenant UNIQUE (tenant_id),
    CONSTRAINT ck_payroll_attendance_rules__component CHECK ((overtime_basis = 'component') = (overtime_component_id IS NOT NULL)),
    CONSTRAINT ck_payroll_attendance_rules__hourly CHECK ((overtime_basis = 'hourly') = (overtime_hourly_minor IS NOT NULL))
);
SELECT setup_tenant_table('payroll_attendance_rules');

-- +goose Down
DROP TABLE IF EXISTS payroll_attendance_rules;
ALTER TABLE staff_attendance DROP COLUMN IF EXISTS overtime_minutes, DROP COLUMN IF EXISTS early_leave;
