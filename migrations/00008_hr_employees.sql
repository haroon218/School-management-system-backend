-- +goose Up
-- M06 (basic): employees. Contracts, documents, leave and staff attendance come later.
-- Also adds the employee FKs left open in M02/M03 and M03 teacher_assignments.

CREATE TABLE employees (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    branch_id         uuid NOT NULL REFERENCES branches(id),
    user_id           uuid REFERENCES users(id),
    employee_code     text NOT NULL,
    first_name        text NOT NULL,
    last_name         text NOT NULL DEFAULT '',
    full_name         text NOT NULL GENERATED ALWAYS AS (btrim(first_name || ' ' || last_name)) STORED,
    gender            text CHECK (gender IN ('male','female','other')),
    dob               date,
    national_id       text,
    phone             text,
    email             citext,
    address           jsonb NOT NULL DEFAULT '{}',
    photo_file_id     uuid REFERENCES files(id),
    department_id     uuid REFERENCES departments(id),
    designation_id    uuid REFERENCES designations(id),
    employment_type   text NOT NULL DEFAULT 'permanent' CHECK (employment_type IN ('permanent','contract','visiting','probation')),
    is_teaching       boolean NOT NULL DEFAULT false,
    joining_date      date NOT NULL,
    exit_date         date,
    status            text NOT NULL DEFAULT 'active' CHECK (status IN ('active','on_leave','resigned','terminated')),
    bank_details_enc  bytea,
    qualifications    jsonb NOT NULL DEFAULT '[]',
    emergency_contact jsonb,
    custom_fields     jsonb NOT NULL DEFAULT '{}',
    created_by        uuid,
    updated_by        uuid,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    deleted_at        timestamptz,
    CONSTRAINT ck_employees__exit CHECK (exit_date IS NULL OR exit_date >= joining_date)
);
CREATE UNIQUE INDEX ux_employees__tenant_code ON employees (tenant_id, employee_code) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX ux_employees__tenant_user ON employees (tenant_id, user_id) WHERE user_id IS NOT NULL AND deleted_at IS NULL;
CREATE INDEX ix_employees__tenant_created ON employees (tenant_id, created_at DESC, id DESC);
CREATE INDEX ix_employees__branch ON employees (branch_id);
CREATE INDEX ix_employees__department ON employees (department_id);
CREATE INDEX ix_employees__designation ON employees (designation_id);
CREATE INDEX ix_employees__user ON employees (user_id);
CREATE INDEX ix_employees__photo ON employees (photo_file_id);
SELECT setup_tenant_table('employees');

ALTER TABLE sections ADD CONSTRAINT fk_sections__class_teacher FOREIGN KEY (class_teacher_id) REFERENCES employees(id);
CREATE INDEX ix_sections__class_teacher ON sections (class_teacher_id);
ALTER TABLE houses ADD CONSTRAINT fk_houses__master FOREIGN KEY (master_employee_id) REFERENCES employees(id);
CREATE INDEX ix_houses__master ON houses (master_employee_id);
ALTER TABLE departments ADD CONSTRAINT fk_departments__head FOREIGN KEY (head_employee_id) REFERENCES employees(id);
CREATE INDEX ix_departments__head ON departments (head_employee_id);
ALTER TABLE branches ADD CONSTRAINT fk_branches__principal FOREIGN KEY (principal_employee_id) REFERENCES employees(id);
CREATE INDEX ix_branches__principal ON branches (principal_employee_id);

CREATE TABLE teacher_assignments (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    section_id       uuid NOT NULL REFERENCES sections(id) ON DELETE CASCADE,
    subject_id       uuid NOT NULL REFERENCES subjects(id),
    employee_id      uuid NOT NULL REFERENCES employees(id),
    role             text NOT NULL DEFAULT 'primary' CHECK (role IN ('primary','assistant')),
    created_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_teacher_assignments__section_subject_employee UNIQUE (section_id, subject_id, employee_id)
);
-- At most one primary teacher per section subject.
CREATE UNIQUE INDEX ux_teacher_assignments__primary ON teacher_assignments (section_id, subject_id) WHERE role = 'primary';
CREATE INDEX ix_teacher_assignments__employee_year ON teacher_assignments (tenant_id, employee_id, academic_year_id);
CREATE INDEX ix_teacher_assignments__subject ON teacher_assignments (subject_id);
CREATE INDEX ix_teacher_assignments__year ON teacher_assignments (academic_year_id);
SELECT setup_tenant_table('teacher_assignments');

-- +goose Down
DROP TABLE IF EXISTS teacher_assignments;
ALTER TABLE branches DROP CONSTRAINT IF EXISTS fk_branches__principal;
ALTER TABLE departments DROP CONSTRAINT IF EXISTS fk_departments__head;
ALTER TABLE houses DROP CONSTRAINT IF EXISTS fk_houses__master;
ALTER TABLE sections DROP CONSTRAINT IF EXISTS fk_sections__class_teacher;
DROP INDEX IF EXISTS ix_branches__principal;
DROP INDEX IF EXISTS ix_departments__head;
DROP INDEX IF EXISTS ix_houses__master;
DROP INDEX IF EXISTS ix_sections__class_teacher;
DROP TABLE IF EXISTS employees;
