-- +goose Up
-- M03 Academic structure. (syllabus_units / lesson_plans arrive in Phase 3; teacher_assignments with employees.)

CREATE TABLE class_levels (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    name       text NOT NULL,
    sort       int NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_class_levels__tenant_name ON class_levels (tenant_id, lower(name));
SELECT setup_tenant_table('class_levels');

CREATE TABLE classes (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants(id),
    branch_id      uuid NOT NULL REFERENCES branches(id),
    class_level_id uuid REFERENCES class_levels(id) ON DELETE SET NULL,
    name           text NOT NULL,
    code           text NOT NULL,
    sort           int NOT NULL DEFAULT 0,
    created_by     uuid,
    updated_by     uuid,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    deleted_at     timestamptz
);
CREATE UNIQUE INDEX ux_classes__branch_code ON classes (tenant_id, branch_id, code) WHERE deleted_at IS NULL;
CREATE INDEX ix_classes__branch ON classes (branch_id);
CREATE INDEX ix_classes__level ON classes (class_level_id);
SELECT setup_tenant_table('classes');

CREATE TABLE sections (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    class_id         uuid NOT NULL REFERENCES classes(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    name             text NOT NULL,
    capacity         int CHECK (capacity > 0),
    class_teacher_id uuid,  -- FK → employees added in 1.8
    room_id          uuid REFERENCES rooms(id),
    created_by       uuid,
    updated_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_sections__class_year_name UNIQUE (class_id, academic_year_id, name)
);
CREATE INDEX ix_sections__tenant_year ON sections (tenant_id, academic_year_id);
CREATE INDEX ix_sections__room ON sections (room_id);
SELECT setup_tenant_table('sections');

CREATE TABLE subjects (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    name            text NOT NULL,
    code            text NOT NULL,
    type            text NOT NULL DEFAULT 'core' CHECK (type IN ('core','elective','co_scholastic')),
    assessment_mode text NOT NULL DEFAULT 'marks' CHECK (assessment_mode IN ('marks','grade')),
    color           text,
    created_by      uuid,
    updated_by      uuid,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    deleted_at      timestamptz
);
CREATE UNIQUE INDEX ux_subjects__tenant_code ON subjects (tenant_id, code) WHERE deleted_at IS NULL;
SELECT setup_tenant_table('subjects');

CREATE TABLE elective_groups (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    class_id         uuid NOT NULL REFERENCES classes(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    name             text NOT NULL,
    min_choices      smallint NOT NULL DEFAULT 1 CHECK (min_choices >= 0),
    max_choices      smallint NOT NULL DEFAULT 1 CHECK (max_choices >= 1),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_elective_groups__choices CHECK (max_choices >= min_choices),
    CONSTRAINT ux_elective_groups__class_year_name UNIQUE (class_id, academic_year_id, name)
);
CREATE INDEX ix_elective_groups__year ON elective_groups (academic_year_id);
SELECT setup_tenant_table('elective_groups');

CREATE TABLE class_subjects (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    class_id          uuid NOT NULL REFERENCES classes(id),
    academic_year_id  uuid NOT NULL REFERENCES academic_years(id),
    subject_id        uuid NOT NULL REFERENCES subjects(id),
    periods_per_week  smallint CHECK (periods_per_week >= 0),
    max_marks         numeric(6,2) CHECK (max_marks > 0),
    pass_marks        numeric(6,2) CHECK (pass_marks >= 0),
    is_optional       boolean NOT NULL DEFAULT false,
    elective_group_id uuid REFERENCES elective_groups(id),
    sort              int NOT NULL DEFAULT 0,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_class_subjects__pass CHECK (pass_marks IS NULL OR max_marks IS NULL OR pass_marks <= max_marks),
    CONSTRAINT ux_class_subjects__class_year_subject UNIQUE (class_id, academic_year_id, subject_id)
);
CREATE INDEX ix_class_subjects__subject ON class_subjects (subject_id);
CREATE INDEX ix_class_subjects__year ON class_subjects (academic_year_id);
CREATE INDEX ix_class_subjects__group ON class_subjects (elective_group_id);
SELECT setup_tenant_table('class_subjects');

CREATE TABLE houses (
    id                 uuid PRIMARY KEY,
    tenant_id          uuid NOT NULL REFERENCES tenants(id),
    branch_id          uuid NOT NULL REFERENCES branches(id),
    name               text NOT NULL,
    color              text NOT NULL DEFAULT '',
    master_employee_id uuid,  -- FK → employees added in 1.8
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_houses__branch_name ON houses (branch_id, lower(name));
CREATE INDEX ix_houses__tenant ON houses (tenant_id);
SELECT setup_tenant_table('houses');

-- +goose Down
DROP TABLE IF EXISTS houses;
DROP TABLE IF EXISTS class_subjects;
DROP TABLE IF EXISTS elective_groups;
DROP TABLE IF EXISTS subjects;
DROP TABLE IF EXISTS sections;
DROP TABLE IF EXISTS classes;
DROP TABLE IF EXISTS class_levels;
