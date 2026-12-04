-- +goose Up
-- M00 Platform & M01 IAM core tables. See docs/DATABASE.md (M00, M01).

-- ── Plans & tenants (global) ─────────────────────────────────────────────
CREATE TABLE plans (
    id                  uuid PRIMARY KEY,
    code                text NOT NULL UNIQUE,
    name                text NOT NULL,
    price_monthly_minor bigint NOT NULL DEFAULT 0 CHECK (price_monthly_minor >= 0),
    price_yearly_minor  bigint NOT NULL DEFAULT 0 CHECK (price_yearly_minor >= 0),
    currency            char(3) NOT NULL DEFAULT 'USD',
    limits              jsonb NOT NULL DEFAULT '{}',
    features            text[] NOT NULL DEFAULT '{}',
    is_public           boolean NOT NULL DEFAULT true,
    sort                int NOT NULL DEFAULT 0,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now()
);
SELECT setup_global_table('plans');

CREATE TABLE tenants (
    id             uuid PRIMARY KEY,
    slug           citext NOT NULL,
    name           text NOT NULL,
    legal_name     text,
    status         text NOT NULL DEFAULT 'trial'
                   CHECK (status IN ('trial','active','past_due','suspended','cancelled','purged')),
    plan_id        uuid NOT NULL REFERENCES plans(id),
    trial_ends_at  timestamptz,
    country        char(2) NOT NULL,
    currency       char(3) NOT NULL,
    timezone       text NOT NULL DEFAULT 'UTC',
    locale         text NOT NULL DEFAULT 'en',
    custom_domain  citext,
    logo_file_id   uuid,
    brand_color    text,
    settings       jsonb NOT NULL DEFAULT '{}',
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    deleted_at     timestamptz,
    CONSTRAINT ck_tenants__slug CHECK (slug ~ '^[a-z0-9][a-z0-9-]{1,38}[a-z0-9]$')
);
CREATE UNIQUE INDEX ux_tenants__slug ON tenants (slug) WHERE deleted_at IS NULL;
CREATE UNIQUE INDEX ux_tenants__custom_domain ON tenants (custom_domain) WHERE custom_domain IS NOT NULL;
SELECT setup_global_table('tenants');

CREATE TABLE subscriptions (
    id                   uuid PRIMARY KEY,
    tenant_id            uuid NOT NULL REFERENCES tenants(id),
    plan_id              uuid NOT NULL REFERENCES plans(id),
    status               text NOT NULL CHECK (status IN ('trialing','active','past_due','cancelled')),
    billing_cycle        text NOT NULL CHECK (billing_cycle IN ('monthly','yearly')),
    current_period_start date NOT NULL,
    current_period_end   date NOT NULL,
    cancel_at            timestamptz,
    gateway              text,
    gateway_ref          text,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_subscriptions__tenant ON subscriptions (tenant_id);
SELECT setup_tenant_table('subscriptions');

CREATE TABLE feature_flags (
    id         uuid PRIMARY KEY,
    key        text NOT NULL,
    tenant_id  uuid REFERENCES tenants(id),
    enabled    boolean NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE NULLS NOT DISTINCT (key, tenant_id)
);
SELECT setup_global_table('feature_flags');

-- ── Users (global) ───────────────────────────────────────────────────────
CREATE TABLE users (
    id                 uuid PRIMARY KEY,
    email              citext,
    phone              text,
    password_hash      text,
    full_name          text NOT NULL,
    avatar_file_id     uuid,
    locale             text,
    email_verified_at  timestamptz,
    phone_verified_at  timestamptz,
    mfa_secret_enc     bytea,
    mfa_enabled        boolean NOT NULL DEFAULT false,
    status             text NOT NULL DEFAULT 'active' CHECK (status IN ('active','locked','disabled')),
    failed_login_count int NOT NULL DEFAULT 0,
    locked_until       timestamptz,
    last_login_at      timestamptz,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    deleted_at         timestamptz,
    CONSTRAINT ck_users__contact CHECK (email IS NOT NULL OR phone IS NOT NULL)
);
CREATE UNIQUE INDEX ux_users__email ON users (email) WHERE email IS NOT NULL AND deleted_at IS NULL;
CREATE UNIQUE INDEX ux_users__phone ON users (phone) WHERE phone IS NOT NULL AND deleted_at IS NULL;
SELECT setup_global_table('users');

CREATE TABLE platform_admins (
    id         uuid PRIMARY KEY,
    user_id    uuid NOT NULL UNIQUE REFERENCES users(id),
    role       text NOT NULL CHECK (role IN ('super_admin','support','billing')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
SELECT setup_global_table('platform_admins');

-- ── Tenant memberships & RBAC ────────────────────────────────────────────
CREATE TABLE tenant_memberships (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    user_id      uuid NOT NULL REFERENCES users(id),
    status       text NOT NULL DEFAULT 'invited' CHECK (status IN ('invited','active','suspended')),
    user_type    text NOT NULL CHECK (user_type IN ('owner','staff','guardian','student')),
    employee_id  uuid,
    guardian_id  uuid,
    student_id   uuid,
    perm_version int NOT NULL DEFAULT 1,
    invited_by   uuid REFERENCES users(id),
    joined_at    timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_tenant_memberships__tenant_user UNIQUE (tenant_id, user_id)
);
CREATE INDEX ix_tenant_memberships__user ON tenant_memberships (user_id);
SELECT setup_tenant_table('tenant_memberships');

CREATE TABLE permissions (
    code        text PRIMARY KEY,
    module      text NOT NULL,
    description text NOT NULL,
    deprecated  boolean NOT NULL DEFAULT false
);

CREATE TABLE roles (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    name        text NOT NULL,
    code        text NOT NULL,
    description text,
    is_system   boolean NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_roles__tenant_code UNIQUE (tenant_id, code)
);
SELECT setup_tenant_table('roles');

CREATE TABLE role_permissions (
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    role_id         uuid NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    permission_code text NOT NULL REFERENCES permissions(code),
    PRIMARY KEY (role_id, permission_code)
);
ALTER TABLE role_permissions ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON role_permissions
    USING (tenant_id = current_tenant_id()) WITH CHECK (tenant_id = current_tenant_id());

CREATE TABLE user_roles (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    membership_id uuid NOT NULL REFERENCES tenant_memberships(id) ON DELETE CASCADE,
    role_id       uuid NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
    branch_id     uuid, -- NULL = all branches (FK added in 00003 once branches exists)
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_user_roles__assignment UNIQUE NULLS NOT DISTINCT (membership_id, role_id, branch_id)
);
CREATE INDEX ix_user_roles__role ON user_roles (role_id);
SELECT setup_tenant_table('user_roles');

-- ── Tokens (global) ──────────────────────────────────────────────────────
CREATE TABLE refresh_tokens (
    id          uuid PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users(id),
    tenant_id   uuid REFERENCES tenants(id),
    token_hash  bytea NOT NULL UNIQUE,
    family_id   uuid NOT NULL,
    parent_id   uuid,
    user_agent  text,
    ip          inet,
    expires_at  timestamptz NOT NULL,
    revoked_at  timestamptz,
    replaced_by uuid,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_refresh_tokens__user ON refresh_tokens (user_id);
CREATE INDEX ix_refresh_tokens__family ON refresh_tokens (family_id);

CREATE TABLE auth_tokens (
    id         uuid PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users(id),
    purpose    text NOT NULL CHECK (purpose IN ('password_reset','email_verify','phone_verify','invite','magic_link')),
    token_hash bytea NOT NULL UNIQUE,
    meta       jsonb,
    expires_at timestamptz NOT NULL,
    used_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_auth_tokens__user ON auth_tokens (user_id, purpose);

-- ── Audit log (partition by month once large; see docs/DATABASE.md) ──────
CREATE TABLE audit_logs (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    actor_user_id   uuid,
    impersonator_id uuid,
    action          text NOT NULL,
    entity_type     text NOT NULL,
    entity_id       uuid,
    branch_id       uuid,
    ip              inet,
    user_agent      text,
    before          jsonb,
    after           jsonb,
    request_id      text,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_audit_logs__entity ON audit_logs (tenant_id, entity_type, entity_id);
CREATE INDEX ix_audit_logs__created ON audit_logs (tenant_id, created_at DESC);
ALTER TABLE audit_logs ENABLE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON audit_logs
    USING (tenant_id = current_tenant_id()) WITH CHECK (tenant_id = current_tenant_id());

-- +goose Down
DROP TABLE IF EXISTS audit_logs, auth_tokens, refresh_tokens, user_roles, role_permissions, roles,
    permissions, tenant_memberships, platform_admins, users, feature_flags, subscriptions, tenants, plans;
