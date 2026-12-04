-- +goose Up
-- Phase 1 auth support: plan seed, tenant brand hue, self-access to memberships across tenants.

-- Tenant branding (OKLCH hue used by the frontend design tokens).
ALTER TABLE tenants ADD COLUMN brand_hue smallint CHECK (brand_hue BETWEEN 0 AND 360);

-- A user must be able to list their OWN memberships in every tenant at login, before a tenant is chosen.
-- Permissive policies are OR-ed with tenant_isolation. The app sets app.user_id per transaction.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION current_app_user_id() RETURNS uuid
LANGUAGE sql STABLE AS $$
    SELECT NULLIF(current_setting('app.user_id', true), '')::uuid
$$;
-- +goose StatementEnd
CREATE POLICY self_access ON tenant_memberships FOR SELECT USING (user_id = current_app_user_id());

-- Subscription plans (global). Limits: -1 = unlimited.
INSERT INTO plans (id, code, name, price_monthly_minor, price_yearly_minor, currency, limits, features, is_public, sort) VALUES
 ('01930000-0000-7000-8000-000000000001', 'trial',      'Free trial', 0,       0,        'USD', '{"students":200,"branches":1,"storage_mb":1024,"sms_credits":100}',   '{M00,M01,M02,M03,M04,M06,M07,M23}', false, 0),
 ('01930000-0000-7000-8000-000000000002', 'starter',    'Starter',    4900,    49000,    'USD', '{"students":500,"branches":1,"storage_mb":5120,"sms_credits":1000}',  '{M00,M01,M02,M03,M04,M06,M07,M08,M12,M23}', true, 1),
 ('01930000-0000-7000-8000-000000000003', 'growth',     'Growth',     14900,   149000,   'USD', '{"students":2000,"branches":5,"storage_mb":51200,"sms_credits":5000}', '{M00,M01,M02,M03,M04,M05,M06,M07,M08,M09,M10,M11,M12,M13,M14,M22,M23,M24}', true, 2),
 ('01930000-0000-7000-8000-000000000004', 'enterprise', 'Enterprise', 0,       0,        'USD', '{"students":-1,"branches":-1,"storage_mb":-1,"sms_credits":-1}',      '{*}', true, 3)
ON CONFLICT (code) DO NOTHING;

-- +goose Down
DELETE FROM plans WHERE code IN ('trial','starter','growth','enterprise');
DROP POLICY IF EXISTS self_access ON tenant_memberships;
DROP FUNCTION IF EXISTS current_app_user_id();
ALTER TABLE tenants DROP COLUMN IF EXISTS brand_hue;
