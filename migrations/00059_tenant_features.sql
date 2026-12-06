-- +goose Up
-- 5.8 Feature flags (M00, D084): a plan's modules (plans.features) plus per-school overrides set from the
-- platform console. Effective modules filter a session's permissions at sign-in.

CREATE TABLE tenant_features (
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    module     text NOT NULL CHECK (module ~ '^M[0-9]{2}$'),
    enabled    boolean NOT NULL,
    reason     text CHECK (length(reason) <= 500),
    set_by     uuid REFERENCES users(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, module)
);
SELECT setup_tenant_table('tenant_features');

-- A trial shows the whole product: every module is open while a school tries Campus OS.
UPDATE plans SET features = '{*}' WHERE code = 'trial';

-- +goose Down
UPDATE plans SET features = '{M00,M01,M02,M03,M04,M06,M07,M23}' WHERE code = 'trial';
DROP TABLE IF EXISTS tenant_features;
