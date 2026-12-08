-- +goose Up
-- Custom fields (6.1, D093): extra fields a school defines for students, guardians and staff. Values live in each
-- record's `custom_fields` jsonb, keyed by `key`; these definitions describe and validate them.
CREATE TABLE custom_field_defs (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    entity      text NOT NULL CHECK (entity IN ('student', 'guardian', 'employee')),
    key         text NOT NULL CHECK (key ~ '^[a-z][a-z0-9_]{1,39}$'),
    label       text NOT NULL CHECK (length(btrim(label)) BETWEEN 1 AND 60),
    type        text NOT NULL CHECK (type IN ('text', 'textarea', 'number', 'date', 'select', 'multiselect',
                                               'boolean', 'phone', 'email')),
    options     jsonb NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(options) = 'array'),
    required    boolean NOT NULL DEFAULT false,
    help        text NOT NULL DEFAULT '' CHECK (length(help) <= 200),
    in_list     boolean NOT NULL DEFAULT false,
    sort_order  int NOT NULL DEFAULT 0,
    is_active   boolean NOT NULL DEFAULT true,
    created_by  uuid REFERENCES users(id),
    updated_by  uuid REFERENCES users(id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, entity, key)
);
CREATE INDEX ix_custom_field_defs__entity ON custom_field_defs (tenant_id, entity, sort_order);
SELECT setup_tenant_table('custom_field_defs');

-- +goose Down
DROP TABLE IF EXISTS custom_field_defs;
