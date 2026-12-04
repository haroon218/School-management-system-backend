-- +goose Up
-- M07 discounts: discount types (manual or rule-based) and per-student discounts with approval.

CREATE TABLE discount_types (
    id                      uuid PRIMARY KEY,
    tenant_id               uuid NOT NULL REFERENCES tenants(id),
    name                    text NOT NULL,
    code                    text NOT NULL,
    kind                    text NOT NULL CHECK (kind IN ('percentage','fixed')),
    percent_hundredths      int CHECK (percent_hundredths BETWEEN 1 AND 10000),  -- 1250 = 12.5 %
    amount_minor            bigint CHECK (amount_minor > 0),
    applies_to_fee_head_ids uuid[],  -- NULL = all fee heads
    max_amount_minor        bigint CHECK (max_amount_minor > 0),
    rule                    text NOT NULL DEFAULT 'manual'
                            CHECK (rule IN ('manual','sibling','staff_child','early_payment','category')),
    rule_config             jsonb NOT NULL DEFAULT '{}',
    requires_approval       boolean NOT NULL DEFAULT true,
    is_active               boolean NOT NULL DEFAULT true,
    created_by              uuid,
    updated_by              uuid,
    created_at              timestamptz NOT NULL DEFAULT now(),
    updated_at              timestamptz NOT NULL DEFAULT now(),
    deleted_at              timestamptz,
    CONSTRAINT ck_discount_types__value CHECK (
        (kind = 'fixed' AND amount_minor IS NOT NULL AND percent_hundredths IS NULL) OR
        (kind = 'percentage' AND amount_minor IS NULL AND (percent_hundredths IS NOT NULL OR rule = 'sibling')))
);
CREATE UNIQUE INDEX ux_discount_types__tenant_code ON discount_types (tenant_id, code) WHERE deleted_at IS NULL;
SELECT setup_tenant_table('discount_types');

CREATE TABLE student_discounts (
    id                 uuid PRIMARY KEY,
    tenant_id          uuid NOT NULL REFERENCES tenants(id),
    student_id         uuid NOT NULL REFERENCES students(id),
    discount_type_id   uuid NOT NULL REFERENCES discount_types(id),
    academic_year_id   uuid NOT NULL REFERENCES academic_years(id),
    percent_hundredths int CHECK (percent_hundredths BETWEEN 1 AND 10000),  -- override of the type's value
    amount_minor       bigint CHECK (amount_minor > 0),
    valid_from         date NOT NULL,
    valid_to           date,
    reason             text NOT NULL,
    status             text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected','revoked')),
    requested_by       uuid,
    decided_by         uuid,
    decided_at         timestamptz,
    decision_note      text,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_student_discounts__dates CHECK (valid_to IS NULL OR valid_to >= valid_from)
);
CREATE UNIQUE INDEX ux_student_discounts__live ON student_discounts (student_id, discount_type_id, academic_year_id)
    WHERE status IN ('pending','approved');
CREATE INDEX ix_student_discounts__tenant_status ON student_discounts (tenant_id, status, created_at DESC);
CREATE INDEX ix_student_discounts__student ON student_discounts (student_id);
CREATE INDEX ix_student_discounts__type ON student_discounts (discount_type_id);
CREATE INDEX ix_student_discounts__year ON student_discounts (academic_year_id);
SELECT setup_tenant_table('student_discounts');

-- +goose Down
DROP TABLE IF EXISTS student_discounts;
DROP TABLE IF EXISTS discount_types;
