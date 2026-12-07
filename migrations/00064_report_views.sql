-- +goose Up
-- Saved report filters (D092): a named set of parameters for one catalog report, private to its owner or shared
-- with everyone in the school who may run that report.
CREATE TABLE report_views (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    user_id    uuid NOT NULL REFERENCES users(id),
    report_id  text NOT NULL CHECK (report_id ~ '^[a-z][a-z_]*\.[a-z][a-z_]*$'),
    name       text NOT NULL CHECK (length(btrim(name)) BETWEEN 1 AND 80),
    params     jsonb NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(params) = 'object'),
    shared     boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, user_id, report_id, name)
);
CREATE INDEX ix_report_views__report ON report_views (tenant_id, report_id);
SELECT setup_tenant_table('report_views');

-- +goose Down
DROP TABLE IF EXISTS report_views;
