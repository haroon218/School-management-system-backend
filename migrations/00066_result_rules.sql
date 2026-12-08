-- +goose Up
-- Result rules (E1, D094): how a class level's results are decided. A school keeps one default set and may assign
-- other sets to class levels (e.g. primary vs secondary). The defaults reproduce the fixed rules before E1.
CREATE TABLE result_rule_sets (
    id                    uuid PRIMARY KEY,
    tenant_id             uuid NOT NULL REFERENCES tenants(id),
    name                  text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 60),
    is_default            boolean NOT NULL DEFAULT false,
    -- paper: each paper's pass marks (falling back to pass_percent when a paper has none); percent: pass_percent of max
    pass_mode             text NOT NULL DEFAULT 'paper' CHECK (pass_mode IN ('paper', 'percent')),
    pass_percent          numeric(5,2) NOT NULL DEFAULT 33 CHECK (pass_percent BETWEEN 0 AND 100),
    -- all: every marks subject must be passed; selected: only pass_subject_ids decide the result
    pass_subjects         text NOT NULL DEFAULT 'all' CHECK (pass_subjects IN ('all', 'selected')),
    pass_subject_ids      uuid[] NOT NULL DEFAULT '{}',
    aggregate_min_percent numeric(5,2) CHECK (aggregate_min_percent BETWEEN 0 AND 100),
    -- failing up to this many subjects gives a supplementary result; NULL = the exams.compartment_max_subjects setting
    supplementary_max     int CHECK (supplementary_max BETWEEN 0 AND 10),
    grace_enabled         boolean NOT NULL DEFAULT false,
    grace_max_percent     numeric(5,2) NOT NULL DEFAULT 0 CHECK (grace_max_percent BETWEEN 0 AND 20),
    grace_max_subjects    int NOT NULL DEFAULT 1 CHECK (grace_max_subjects BETWEEN 1 AND 10),
    medical_policy        text NOT NULL DEFAULT 'fail' CHECK (medical_policy IN ('fail', 'exempt')),
    round_marks           text NOT NULL DEFAULT 'none' CHECK (round_marks IN ('none', 'nearest', 'up')),
    rank_method           text NOT NULL DEFAULT 'competition' CHECK (rank_method IN ('competition', 'dense')),
    rank_passed_only      boolean NOT NULL DEFAULT false,
    created_by            uuid REFERENCES users(id),
    updated_by            uuid REFERENCES users(id),
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, name)
);
CREATE UNIQUE INDEX ux_result_rule_sets__default ON result_rule_sets (tenant_id) WHERE is_default;
SELECT setup_tenant_table('result_rule_sets');

-- One set per class level; levels without one use the default set.
CREATE TABLE result_rule_levels (
    tenant_id      uuid NOT NULL REFERENCES tenants(id),
    rule_set_id    uuid NOT NULL REFERENCES result_rule_sets(id) ON DELETE CASCADE,
    class_level_id uuid NOT NULL REFERENCES class_levels(id) ON DELETE CASCADE,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, class_level_id)
);
CREATE INDEX ix_result_rule_levels__set ON result_rule_levels (rule_set_id);
SELECT setup_tenant_table('result_rule_levels');

-- Why a student was absent (with is_absent): medical absence may be excused by the rules.
ALTER TABLE marks ADD COLUMN absence_reason text CHECK (absence_reason IN ('absent', 'medical', 'leave'));

-- Grace given and a short explanation of the outcome ("Passed with 2 grace marks in Mathematics").
ALTER TABLE results ADD COLUMN grace_total numeric(8,2) NOT NULL DEFAULT 0,
                    ADD COLUMN outcome_note text NOT NULL DEFAULT '',
                    ADD COLUMN rule_set_id uuid REFERENCES result_rule_sets(id) ON DELETE SET NULL;
ALTER TABLE result_subjects ADD COLUMN grace numeric(8,2) NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE result_subjects DROP COLUMN IF EXISTS grace;
ALTER TABLE results DROP COLUMN IF EXISTS grace_total, DROP COLUMN IF EXISTS outcome_note, DROP COLUMN IF EXISTS rule_set_id;
ALTER TABLE marks DROP COLUMN IF EXISTS absence_reason;
DROP TABLE IF EXISTS result_rule_levels;
DROP TABLE IF EXISTS result_rule_sets;
