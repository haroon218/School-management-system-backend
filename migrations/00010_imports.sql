-- +goose Up
-- M24 import framework (first user: M04 student CSV import). Rows are kept inline until file uploads land (1.16).

CREATE TABLE imports (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    entity           text NOT NULL CHECK (entity IN ('students')),
    branch_id        uuid REFERENCES branches(id),
    academic_year_id uuid REFERENCES academic_years(id),
    file_id          uuid REFERENCES files(id),
    file_name        text,
    mapping          jsonb NOT NULL DEFAULT '{}',
    options          jsonb NOT NULL DEFAULT '{}',
    rows             jsonb NOT NULL DEFAULT '[]',
    status           text NOT NULL DEFAULT 'uploaded'
                     CHECK (status IN ('uploaded','validating','validated','committing','done','failed')),
    total_rows       int NOT NULL DEFAULT 0,
    error_rows       int NOT NULL DEFAULT 0,
    committed_rows   int NOT NULL DEFAULT 0,
    errors           jsonb NOT NULL DEFAULT '[]',
    error_file_id    uuid REFERENCES files(id),
    failure          text,
    created_by       uuid,
    updated_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    finished_at      timestamptz
);
CREATE INDEX ix_imports__tenant_created ON imports (tenant_id, created_at DESC);
CREATE INDEX ix_imports__branch ON imports (branch_id);
CREATE INDEX ix_imports__year ON imports (academic_year_id);
CREATE INDEX ix_imports__file ON imports (file_id);
CREATE INDEX ix_imports__error_file ON imports (error_file_id);
SELECT setup_tenant_table('imports');

-- +goose Down
DROP TABLE IF EXISTS imports;
