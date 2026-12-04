-- M00 Platform & sign-up queries.

-- name: GetPlanByCode :one
SELECT id, code, name, limits FROM plans WHERE code = @code;

-- name: SlugExists :one
SELECT EXISTS (SELECT 1 FROM tenants WHERE slug = @slug AND deleted_at IS NULL);

-- name: InsertTenant :exec
INSERT INTO tenants (id, slug, name, status, plan_id, trial_ends_at, country, currency, timezone, locale)
VALUES (@id, @slug, @name, 'trial', @plan_id, @trial_ends_at, @country, @currency, @timezone, @locale);

-- name: InsertSubscription :exec
INSERT INTO subscriptions (id, tenant_id, plan_id, status, billing_cycle, current_period_start, current_period_end)
VALUES (@id, @tenant_id, @plan_id, 'trialing', 'monthly', @period_start, @period_end);
