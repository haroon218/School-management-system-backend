-- +goose Up
-- M02 School Setup core: branches, academic years, terms, settings, sequences, files.

CREATE TABLE branches (
    id                    uuid PRIMARY KEY,
    tenant_id             uuid NOT NULL REFERENCES tenants(id),
    name                  text NOT NULL,
    code                  text NOT NULL,
    address               jsonb NOT NULL DEFAULT '{}',
    phone                 text,
    email                 citext,
    principal_employee_id uuid,
    is_main               boolean NOT NULL DEFAULT false,
    settings              jsonb NOT NULL DEFAULT '{}',
    status                text NOT NULL DEFAULT 'active' CHECK (status IN ('active','inactive')),
    created_by            uuid,
    updated_by            uuid,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    deleted_at            timestamptz
);
CREATE UNIQUE INDEX ux_branches__tenant_code ON branches (tenant_id, code) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX ux_branches__tenant_main ON branches (tenant_id) WHERE is_main AND deleted_at IS NULL;
SELECT setup_tenant_table('branches');

ALTER TABLE user_roles
    ADD CONSTRAINT fk_user_roles__branch FOREIGN KEY (branch_id) REFERENCES branches(id) ON DELETE CASCADE;

CREATE TABLE academic_years (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    branch_id  uuid NOT NULL REFERENCES branches(id),
    name       text NOT NULL,
    start_date date NOT NULL,
    end_date   date NOT NULL,
    status     text NOT NULL DEFAULT 'planned' CHECK (status IN ('planned','active','closed')),
    created_by uuid,
    updated_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_academic_years__dates CHECK (end_date > start_date),
    CONSTRAINT ux_academic_years__branch_name UNIQUE (branch_id, name)
);
CREATE UNIQUE INDEX ux_academic_years__one_active ON academic_years (branch_id) WHERE status = 'active';
CREATE INDEX ix_academic_years__tenant ON academic_years (tenant_id);
SELECT setup_tenant_table('academic_years');

CREATE TABLE terms (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id) ON DELETE CASCADE,
    name             text NOT NULL,
    sequence         smallint NOT NULL,
    start_date       date NOT NULL,
    end_date         date NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_terms__dates CHECK (end_date > start_date),
    CONSTRAINT ux_terms__year_seq UNIQUE (academic_year_id, sequence)
);
SELECT setup_tenant_table('terms');

CREATE TABLE settings (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    branch_id  uuid REFERENCES branches(id),
    key        text NOT NULL,
    value      jsonb NOT NULL,
    updated_by uuid,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_settings__scope_key UNIQUE NULLS NOT DISTINCT (tenant_id, branch_id, key)
);
SELECT setup_tenant_table('settings');

CREATE TABLE number_sequences (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid REFERENCES branches(id),
    academic_year_id uuid REFERENCES academic_years(id),
    kind             text NOT NULL CHECK (kind IN ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note')),
    prefix           text NOT NULL DEFAULT '',
    next_value       bigint NOT NULL DEFAULT 1 CHECK (next_value > 0),
    padding          smallint NOT NULL DEFAULT 5,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_number_sequences__scope UNIQUE NULLS NOT DISTINCT (tenant_id, branch_id, academic_year_id, kind)
);
SELECT setup_tenant_table('number_sequences');

CREATE TABLE files (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    owner_type  text NOT NULL,
    owner_id    uuid,
    bucket_key  text NOT NULL UNIQUE,
    file_name   text NOT NULL,
    mime        text NOT NULL,
    size_bytes  bigint NOT NULL CHECK (size_bytes >= 0),
    checksum    text,
    uploaded_by uuid NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    deleted_at  timestamptz
);
CREATE INDEX ix_files__owner ON files (tenant_id, owner_type, owner_id);
SELECT setup_tenant_table('files');

-- +goose Down
DROP TABLE IF EXISTS files, number_sequences, settings, terms, academic_years;
ALTER TABLE user_roles DROP CONSTRAINT IF EXISTS fk_user_roles__branch;
DROP TABLE IF EXISTS branches;
