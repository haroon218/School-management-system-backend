-- +goose Up
-- M08 attendance: daily student attendance per section (per-period rows arrive with the timetable, M09),
-- and basic staff attendance. Biometric devices and leave requests come later.

CREATE TABLE attendance_sessions (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid NOT NULL REFERENCES branches(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    section_id       uuid NOT NULL REFERENCES sections(id),
    date             date NOT NULL,
    period_id        uuid,  -- NULL = daily register; FK → periods added with the timetable
    subject_id       uuid REFERENCES subjects(id),
    taken_by         uuid,
    taken_at         timestamptz NOT NULL,
    updated_by       uuid,
    is_locked        boolean NOT NULL DEFAULT false,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_attendance_sessions__section_date_period UNIQUE NULLS NOT DISTINCT (section_id, date, period_id)
);
CREATE INDEX ix_attendance_sessions__branch_date ON attendance_sessions (tenant_id, branch_id, date);
CREATE INDEX ix_attendance_sessions__year ON attendance_sessions (academic_year_id);
SELECT setup_tenant_table('attendance_sessions');

-- Not partitioned yet (see DECISIONS): a day of a 2,000-student school is 2,000 rows.
CREATE TABLE attendance_records (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    session_id uuid NOT NULL REFERENCES attendance_sessions(id) ON DELETE CASCADE,
    student_id uuid NOT NULL REFERENCES students(id),
    date       date NOT NULL,
    status     text NOT NULL CHECK (status IN ('present','absent','late','half_day','leave','excused')),
    remarks    text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_attendance_records__session_student UNIQUE (session_id, student_id)
);
CREATE INDEX ix_attendance_records__student_date ON attendance_records (tenant_id, student_id, date);
SELECT setup_tenant_table('attendance_records');

CREATE TABLE staff_attendance (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    branch_id   uuid NOT NULL REFERENCES branches(id),
    employee_id uuid NOT NULL REFERENCES employees(id),
    date        date NOT NULL,
    status      text NOT NULL CHECK (status IN ('present','absent','late','half_day','leave')),
    remarks     text,
    marked_by   uuid,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_staff_attendance__employee_date UNIQUE (employee_id, date)
);
CREATE INDEX ix_staff_attendance__branch_date ON staff_attendance (tenant_id, branch_id, date);
SELECT setup_tenant_table('staff_attendance');

-- Existing tenants: give the new permissions to the system roles that get them at sign-up
-- (rbac.RoleTemplates). The API upserts the catalog on start; insert the codes here first for the FK.
INSERT INTO permissions (code, module, description) VALUES
    ('attendance.student.view', 'attendance', 'View student attendance, registers and summaries'),
    ('attendance.student.manage', 'attendance', 'Mark student attendance for any section'),
    ('attendance.section.update', 'attendance', 'Mark attendance for own sections (class or subject teacher)'),
    ('attendance.override.manage', 'attendance', 'Edit attendance past the edit window, on closed days or in closed years'),
    ('attendance.staff.view', 'attendance', 'View staff attendance'),
    ('attendance.staff.manage', 'attendance', 'Mark staff attendance')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, g.code
FROM roles r
JOIN (VALUES
    ('owner', 'attendance.student.view'), ('owner', 'attendance.student.manage'), ('owner', 'attendance.section.update'),
    ('owner', 'attendance.override.manage'), ('owner', 'attendance.staff.view'), ('owner', 'attendance.staff.manage'),
    ('principal', 'attendance.student.view'), ('principal', 'attendance.student.manage'), ('principal', 'attendance.section.update'),
    ('principal', 'attendance.override.manage'), ('principal', 'attendance.staff.view'), ('principal', 'attendance.staff.manage'),
    ('branch_admin', 'attendance.student.view'), ('branch_admin', 'attendance.student.manage'), ('branch_admin', 'attendance.section.update'),
    ('branch_admin', 'attendance.override.manage'), ('branch_admin', 'attendance.staff.view'), ('branch_admin', 'attendance.staff.manage'),
    ('hr_manager', 'attendance.staff.view'), ('hr_manager', 'attendance.staff.manage'),
    ('teacher', 'attendance.student.view'), ('teacher', 'attendance.section.update'),
    ('class_teacher', 'attendance.student.view'), ('class_teacher', 'attendance.section.update')
) AS g(role_code, code) ON g.role_code = r.code
WHERE r.is_system
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'attendance.%';
DELETE FROM permissions WHERE code LIKE 'attendance.%';
DROP TABLE IF EXISTS staff_attendance;
DROP TABLE IF EXISTS attendance_records;
DROP TABLE IF EXISTS attendance_sessions;
