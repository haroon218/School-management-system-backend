-- +goose Up
-- M07 Fees setup: fee heads, fee structures (+ lines), installment plans.

CREATE TABLE fee_heads (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    name          text NOT NULL,
    code          text NOT NULL,
    frequency     text NOT NULL CHECK (frequency IN ('one_time','monthly','quarterly','term','yearly')),
    is_refundable boolean NOT NULL DEFAULT false,
    is_taxable    boolean NOT NULL DEFAULT false,
    gl_account_id uuid,  -- FK → accounts added with M14
    sort          int NOT NULL DEFAULT 0,
    created_by    uuid,
    updated_by    uuid,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    deleted_at    timestamptz
);
CREATE UNIQUE INDEX ux_fee_heads__tenant_code ON fee_heads (tenant_id, code) WHERE deleted_at IS NULL;
SELECT setup_tenant_table('fee_heads');

CREATE TABLE fee_structures (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid NOT NULL REFERENCES branches(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    class_id         uuid NOT NULL REFERENCES classes(id),
    student_category text,  -- NULL = default for the class; e.g. 'new_admission' overrides it
    name             text NOT NULL,
    is_active        boolean NOT NULL DEFAULT true,
    created_by       uuid,
    updated_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_fee_structures__year_class_category UNIQUE NULLS NOT DISTINCT (academic_year_id, class_id, student_category)
);
CREATE INDEX ix_fee_structures__tenant_branch_year ON fee_structures (tenant_id, branch_id, academic_year_id);
CREATE INDEX ix_fee_structures__branch ON fee_structures (branch_id);
CREATE INDEX ix_fee_structures__class ON fee_structures (class_id);
SELECT setup_tenant_table('fee_structures');

CREATE TABLE fee_structure_lines (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    fee_structure_id  uuid NOT NULL REFERENCES fee_structures(id) ON DELETE CASCADE,
    fee_head_id       uuid NOT NULL REFERENCES fee_heads(id),
    amount_minor      bigint NOT NULL CHECK (amount_minor >= 0),
    frequency         text NOT NULL CHECK (frequency IN ('one_time','monthly','quarterly','term','yearly')),
    applicable_months smallint[] CHECK (applicable_months <@ ARRAY[1,2,3,4,5,6,7,8,9,10,11,12]::smallint[]),
    due_day           smallint CHECK (due_day BETWEEN 1 AND 28),
    sort              int NOT NULL DEFAULT 0,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_fee_structure_lines__head UNIQUE (fee_structure_id, fee_head_id)
);
CREATE INDEX ix_fee_structure_lines__head ON fee_structure_lines (fee_head_id);
SELECT setup_tenant_table('fee_structure_lines');

CREATE TABLE installment_plans (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    fee_structure_id uuid NOT NULL REFERENCES fee_structures(id) ON DELETE CASCADE,
    name             text NOT NULL,
    installments     jsonb NOT NULL,  -- [{"seq":1,"label":"Q1","due_date":"2026-04-10","percent":25}]
    is_default       boolean NOT NULL DEFAULT false,
    created_by       uuid,
    updated_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_installment_plans__name UNIQUE (fee_structure_id, name)
);
CREATE UNIQUE INDEX ux_installment_plans__default ON installment_plans (fee_structure_id) WHERE is_default;
SELECT setup_tenant_table('installment_plans');

-- +goose Down
DROP TABLE IF EXISTS installment_plans;
DROP TABLE IF EXISTS fee_structure_lines;
DROP TABLE IF EXISTS fee_structures;
DROP TABLE IF EXISTS fee_heads;
