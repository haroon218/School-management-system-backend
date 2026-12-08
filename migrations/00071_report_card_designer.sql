-- +goose Up
-- E7 (D100): report card layouts per class level, a remarks bank, the issue date printed on cards and
-- parents' acknowledgement of a published report card.

CREATE TABLE report_card_layouts (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    name        text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 60),
    is_default  boolean NOT NULL DEFAULT false,
    -- the blocks printed, in order (marks, graded, summary, rank, attendance, graph, co_scholastic, achievements,
    -- remarks, grade_key, signatures); the header and student details always print
    blocks      text[] NOT NULL CHECK (cardinality(blocks) BETWEEN 1 AND 20),
    heading     text NOT NULL DEFAULT '' CHECK (length(heading) <= 80),   -- '' = the exam's name
    footer_note text NOT NULL DEFAULT '' CHECK (length(footer_note) <= 300),
    signatures  text[] NOT NULL DEFAULT '{}' CHECK (cardinality(signatures) <= 4),
    created_by  uuid,
    updated_by  uuid,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_report_card_layouts__tenant_name ON report_card_layouts (tenant_id, lower(name));
CREATE UNIQUE INDEX ux_report_card_layouts__tenant_default ON report_card_layouts (tenant_id) WHERE is_default;
SELECT setup_tenant_table('report_card_layouts');

CREATE TABLE report_card_layout_levels (
    tenant_id      uuid NOT NULL REFERENCES tenants(id),
    layout_id      uuid NOT NULL REFERENCES report_card_layouts(id) ON DELETE CASCADE,
    class_level_id uuid NOT NULL REFERENCES class_levels(id) ON DELETE CASCADE,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, class_level_id)
);
CREATE INDEX ix_report_card_layout_levels__layout ON report_card_layout_levels (layout_id);
SELECT setup_tenant_table('report_card_layout_levels');

-- Ready-made remarks, suggested for results whose percentage falls in the band.
CREATE TABLE remark_bank (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    body        text NOT NULL CHECK (length(btrim(body)) BETWEEN 1 AND 300),
    kind        text NOT NULL DEFAULT 'both' CHECK (kind IN ('teacher', 'principal', 'both')),
    min_percent numeric(5,2) NOT NULL DEFAULT 0 CHECK (min_percent BETWEEN 0 AND 100),
    max_percent numeric(5,2) NOT NULL DEFAULT 100 CHECK (max_percent BETWEEN 0 AND 100),
    created_by  uuid,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_remark_bank__band CHECK (min_percent <= max_percent)
);
CREATE INDEX ix_remark_bank__tenant ON remark_bank (tenant_id);
SELECT setup_tenant_table('remark_bank');

-- The date printed on report cards ("Issued on"); NULL = the publish date.
ALTER TABLE exams ADD COLUMN report_issue_date date;
ALTER TABLE result_aggregations ADD COLUMN report_issue_date date;

-- A guardian confirming they have seen a published report card.
CREATE TABLE result_acknowledgements (
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    result_id       uuid NOT NULL REFERENCES results(id) ON DELETE CASCADE,
    user_id         uuid NOT NULL,
    comment         text NOT NULL DEFAULT '' CHECK (length(comment) <= 500),
    acknowledged_at timestamptz NOT NULL DEFAULT now(),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, result_id)
);
SELECT setup_tenant_table('result_acknowledgements');

-- +goose Down
DROP TABLE IF EXISTS result_acknowledgements;
ALTER TABLE result_aggregations DROP COLUMN IF EXISTS report_issue_date;
ALTER TABLE exams DROP COLUMN IF EXISTS report_issue_date;
DROP TABLE IF EXISTS remark_bank;
DROP TABLE IF EXISTS report_card_layout_levels;
DROP TABLE IF EXISTS report_card_layouts;
