-- +goose Up
-- 5.10 Impersonation (M00, D086): Campus OS support views a school as one of its staff, read-only and
-- time-boxed. Each session is one row; the console gets a one-time code that a new tab redeems.

CREATE TABLE platform_impersonations (
    id              uuid PRIMARY KEY,
    admin_user_id   uuid NOT NULL REFERENCES users(id),
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    membership_id   uuid NOT NULL REFERENCES tenant_memberships(id),
    user_id         uuid NOT NULL REFERENCES users(id),
    reason          text NOT NULL CHECK (length(reason) BETWEEN 1 AND 500),
    minutes         int  NOT NULL CHECK (minutes BETWEEN 5 AND 60),
    code_hash       bytea NOT NULL UNIQUE,
    code_expires_at timestamptz NOT NULL,
    started_at      timestamptz,
    expires_at      timestamptz,
    ended_at        timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_platform_impersonations__tenant ON platform_impersonations (tenant_id, created_at DESC);
SELECT setup_global_table('platform_impersonations');

-- +goose Down
DROP TABLE IF EXISTS platform_impersonations;
