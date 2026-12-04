-- +goose Up
-- M04 Students & guardians.

CREATE TABLE students (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    branch_id       uuid NOT NULL REFERENCES branches(id),
    admission_no    text NOT NULL,
    first_name      text NOT NULL,
    last_name       text NOT NULL DEFAULT '',
    full_name       text NOT NULL GENERATED ALWAYS AS (btrim(first_name || ' ' || last_name)) STORED,
    dob             date NOT NULL,
    gender          text NOT NULL CHECK (gender IN ('male','female','other')),
    blood_group     text CHECK (blood_group IN ('A+','A-','B+','B-','AB+','AB-','O+','O-')),
    national_id     text,
    religion        text,
    nationality     char(2),
    photo_file_id   uuid REFERENCES files(id),
    address         jsonb NOT NULL DEFAULT '{}',
    previous_school text,
    medical_notes   text,
    admission_date  date NOT NULL,
    category        text,
    house_id        uuid REFERENCES houses(id),
    status          text NOT NULL DEFAULT 'active' CHECK (status IN ('active','alumni','left','transferred','suspended')),
    custom_fields   jsonb NOT NULL DEFAULT '{}',
    created_by      uuid,
    updated_by      uuid,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    deleted_at      timestamptz
);
CREATE UNIQUE INDEX ux_students__tenant_admission ON students (tenant_id, admission_no) WHERE deleted_at IS NULL;
CREATE INDEX ix_students__tenant_created ON students (tenant_id, created_at DESC, id DESC);
CREATE INDEX ix_students__branch ON students (branch_id);
CREATE INDEX ix_students__house ON students (house_id);
CREATE INDEX ix_students__photo ON students (photo_file_id);
CREATE INDEX ix_students__name_trgm ON students USING gin (full_name gin_trgm_ops);
SELECT setup_tenant_table('students');

CREATE TABLE guardians (
    id                  uuid PRIMARY KEY,
    tenant_id           uuid NOT NULL REFERENCES tenants(id),
    user_id             uuid REFERENCES users(id),
    full_name           text NOT NULL,
    phone               text NOT NULL,
    alt_phone           text,
    email               citext,
    national_id         text,
    occupation          text,
    employer            text,
    annual_income_minor bigint CHECK (annual_income_minor >= 0),
    address             jsonb NOT NULL DEFAULT '{}',
    photo_file_id       uuid REFERENCES files(id),
    custom_fields       jsonb NOT NULL DEFAULT '{}',
    created_by          uuid,
    updated_by          uuid,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now(),
    deleted_at          timestamptz
);
CREATE INDEX ix_guardians__tenant_phone ON guardians (tenant_id, phone);
CREATE UNIQUE INDEX ux_guardians__tenant_user ON guardians (tenant_id, user_id) WHERE user_id IS NOT NULL AND deleted_at IS NULL;
CREATE INDEX ix_guardians__user ON guardians (user_id);
CREATE INDEX ix_guardians__photo ON guardians (photo_file_id);
CREATE INDEX ix_guardians__name_trgm ON guardians USING gin (full_name gin_trgm_ops);
SELECT setup_tenant_table('guardians');

CREATE TABLE student_guardians (
    id                 uuid PRIMARY KEY,
    tenant_id          uuid NOT NULL REFERENCES tenants(id),
    student_id         uuid NOT NULL REFERENCES students(id),
    guardian_id        uuid NOT NULL REFERENCES guardians(id),
    relationship       text NOT NULL CHECK (relationship IN ('father','mother','guardian','grandparent','sibling','uncle','aunt','other')),
    is_primary_contact boolean NOT NULL DEFAULT false,
    is_fee_payer       boolean NOT NULL DEFAULT false,
    can_pickup         boolean NOT NULL DEFAULT true,
    lives_with         boolean NOT NULL DEFAULT true,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_student_guardians__pair UNIQUE (student_id, guardian_id)
);
CREATE UNIQUE INDEX ux_student_guardians__primary ON student_guardians (student_id) WHERE is_primary_contact;
CREATE INDEX ix_student_guardians__guardian ON student_guardians (guardian_id);
CREATE INDEX ix_student_guardians__tenant ON student_guardians (tenant_id);
SELECT setup_tenant_table('student_guardians');

CREATE TABLE enrollments (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    student_id       uuid NOT NULL REFERENCES students(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    class_id         uuid NOT NULL REFERENCES classes(id),
    section_id       uuid REFERENCES sections(id),
    roll_no          text,
    status           text NOT NULL DEFAULT 'active' CHECK (status IN ('active','promoted','detained','transferred','left','graduated','suspended')),
    enrolled_on      date NOT NULL,
    left_on          date,
    leave_reason     text,
    created_by       uuid,
    updated_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_enrollments__student_year ON enrollments (student_id, academic_year_id) WHERE status <> 'transferred';
CREATE UNIQUE INDEX ux_enrollments__section_roll ON enrollments (section_id, roll_no) WHERE roll_no IS NOT NULL AND status = 'active';
CREATE INDEX ix_enrollments__tenant_section_status ON enrollments (tenant_id, section_id, status);
CREATE INDEX ix_enrollments__year_class ON enrollments (academic_year_id, class_id);
CREATE INDEX ix_enrollments__class ON enrollments (class_id);
CREATE INDEX ix_enrollments__section ON enrollments (section_id);
SELECT setup_tenant_table('enrollments');

CREATE TABLE student_electives (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    enrollment_id    uuid NOT NULL REFERENCES enrollments(id) ON DELETE CASCADE,
    class_subject_id uuid NOT NULL REFERENCES class_subjects(id),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_student_electives__pair UNIQUE (enrollment_id, class_subject_id)
);
CREATE INDEX ix_student_electives__class_subject ON student_electives (class_subject_id);
CREATE INDEX ix_student_electives__tenant ON student_electives (tenant_id);
SELECT setup_tenant_table('student_electives');

CREATE TABLE student_documents (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    student_id  uuid NOT NULL REFERENCES students(id),
    type        text NOT NULL,
    file_id     uuid NOT NULL REFERENCES files(id),
    verified_by uuid,
    verified_at timestamptz,
    created_by  uuid,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_student_documents__student ON student_documents (student_id);
CREATE INDEX ix_student_documents__file ON student_documents (file_id);
CREATE INDEX ix_student_documents__tenant ON student_documents (tenant_id);
SELECT setup_tenant_table('student_documents');

CREATE TABLE student_transfers (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants(id),
    student_id     uuid NOT NULL REFERENCES students(id),
    from_branch_id uuid NOT NULL REFERENCES branches(id),
    to_branch_id   uuid NOT NULL REFERENCES branches(id),
    date           date NOT NULL,
    reason         text,
    approved_by    uuid,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_student_transfers__student ON student_transfers (student_id);
CREATE INDEX ix_student_transfers__from ON student_transfers (from_branch_id);
CREATE INDEX ix_student_transfers__to ON student_transfers (to_branch_id);
CREATE INDEX ix_student_transfers__tenant ON student_transfers (tenant_id);
SELECT setup_tenant_table('student_transfers');

-- +goose Down
DROP TABLE IF EXISTS student_transfers;
DROP TABLE IF EXISTS student_documents;
DROP TABLE IF EXISTS student_electives;
DROP TABLE IF EXISTS enrollments;
DROP TABLE IF EXISTS student_guardians;
DROP TABLE IF EXISTS guardians;
DROP TABLE IF EXISTS students;
