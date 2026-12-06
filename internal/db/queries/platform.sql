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

-- 5.5 Platform console (D080). Cross-tenant figures come from the owner-rights views in 00058.

-- name: InsertTenantStatusEvent :exec
INSERT INTO tenant_status_events (id, tenant_id, from_status, to_status, reason, changed_by)
VALUES (@id, @tenant_id, sqlc.narg('from_status'), @to_status, sqlc.narg('reason'), sqlc.narg('changed_by'));

-- name: PlatformTenants :many
SELECT t.id, t.slug::text AS slug, t.name, t.status, t.country::text AS country, t.currency::text AS currency,
       t.trial_ends_at, t.created_at,
       p.code AS plan_code, p.name AS plan_name, p.price_monthly_minor, p.price_yearly_minor,
       p.currency::text AS plan_currency,
       COALESCE(s.billing_cycle, 'monthly')::text AS billing_cycle,
       COALESCE(s.status, '')::text AS subscription_status,
       s.current_period_end,
       COALESCE(u.students, 0)::bigint AS students, COALESCE(u.staff, 0)::bigint AS staff,
       COALESCE(u.branches, 0)::bigint AS branches, COALESCE(u.users, 0)::bigint AS users,
       COALESCE(u.last_active_at, 'epoch')::timestamptz AS last_active_at -- epoch = never
FROM tenants t
JOIN plans p ON p.id = t.plan_id
LEFT JOIN platform_subscriptions s ON s.tenant_id = t.id
LEFT JOIN platform_tenant_usage u ON u.tenant_id = t.id
WHERE t.deleted_at IS NULL
ORDER BY t.created_at DESC, t.id;

-- name: PlatformTenantStatus :one
SELECT status FROM tenants WHERE id = @id AND deleted_at IS NULL FOR UPDATE;

-- name: PlatformSetTenantStatus :exec
UPDATE tenants SET status = @status WHERE id = @id;

-- name: PlatformSetTenantPlan :exec
UPDATE tenants SET plan_id = @plan_id WHERE id = @id;

-- name: PlatformSetSubscriptionStatus :exec
UPDATE subscriptions SET status = @status
WHERE id = (SELECT s.id FROM subscriptions s WHERE s.tenant_id = @tenant_id::uuid ORDER BY s.created_at DESC LIMIT 1);

-- name: PlatformSetSubscriptionPlan :exec
UPDATE subscriptions SET plan_id = @plan_id, billing_cycle = @billing_cycle
WHERE id = (SELECT s.id FROM subscriptions s WHERE s.tenant_id = @tenant_id::uuid ORDER BY s.created_at DESC LIMIT 1);

-- name: PlatformPlans :many
SELECT id, code, name, price_monthly_minor, price_yearly_minor, currency::text AS currency, is_public, sort
FROM plans ORDER BY sort, code;

-- name: PlatformPlanByCode :one
SELECT id, code FROM plans WHERE code = @code;

-- name: PlatformStatusEvents :many
SELECT e.id, e.from_status, e.to_status, e.reason, e.created_at, u.full_name AS changed_by_name
FROM tenant_status_events e
LEFT JOIN users u ON u.id = e.changed_by
WHERE e.tenant_id = @tenant_id
ORDER BY e.created_at DESC, e.id DESC;

-- Each tenant's status as of @at (the latest event at or before it).
-- name: PlatformStatusAsOf :many
SELECT DISTINCT ON (tenant_id) tenant_id, to_status
FROM tenant_status_events
WHERE created_at <= @at
ORDER BY tenant_id, created_at DESC, id DESC;

-- name: PlatformEventsSince :many
SELECT tenant_id, from_status, to_status, created_at
FROM tenant_status_events
WHERE created_at >= @since
ORDER BY created_at;

-- Trials whose trial period is over (5.6 expiry job).
-- name: PlatformExpiredTrials :many
SELECT id FROM tenants
WHERE status = 'trial' AND trial_ends_at IS NOT NULL AND trial_ends_at <= @now::timestamptz AND deleted_at IS NULL
ORDER BY trial_ends_at;

-- 5.8 Feature flags (D084) ─────────────────────────────────────────────────────────────────────────────

-- name: TenantPlanFeatures :one
SELECT p.features FROM tenants t JOIN plans p ON p.id = t.plan_id WHERE t.id = @id;

-- name: TenantFeatureOverrides :many
SELECT f.module, f.enabled, f.reason, f.updated_at, u.full_name AS set_by_name
FROM tenant_features f
LEFT JOIN users u ON u.id = f.set_by
WHERE f.tenant_id = @tenant_id
ORDER BY f.module;

-- name: UpsertTenantFeature :exec
INSERT INTO tenant_features (tenant_id, module, enabled, reason, set_by)
VALUES (@tenant_id, @module, @enabled, @reason, @set_by)
ON CONFLICT (tenant_id, module) DO UPDATE
SET enabled = EXCLUDED.enabled, reason = EXCLUDED.reason, set_by = EXCLUDED.set_by;

-- name: DeleteTenantFeature :execrows
DELETE FROM tenant_features WHERE tenant_id = @tenant_id AND module = @module;

-- 5.9 Platform announcements (D085) ───────────────────────────────────────────────────────────────────

-- name: PlatformAnnouncements :many
SELECT a.id, a.title, a.body, a.tone, a.audience, a.starts_at, a.ends_at, a.archived_at, a.created_at,
       u.full_name AS created_by_name,
       (SELECT count(*) FROM platform_announcement_dismissals d WHERE d.announcement_id = a.id) AS dismissals
FROM platform_announcements a
LEFT JOIN users u ON u.id = a.created_by
ORDER BY a.starts_at DESC, a.id DESC;

-- name: InsertPlatformAnnouncement :exec
INSERT INTO platform_announcements (id, title, body, tone, audience, starts_at, ends_at, created_by)
VALUES (@id, @title, @body, @tone, @audience, @starts_at, @ends_at, @created_by);

-- name: UpdatePlatformAnnouncement :execrows
UPDATE platform_announcements
SET title = @title, body = @body, tone = @tone, audience = @audience, starts_at = @starts_at, ends_at = @ends_at
WHERE id = @id AND archived_at IS NULL;

-- name: ArchivePlatformAnnouncement :execrows
UPDATE platform_announcements SET archived_at = @at WHERE id = @id AND archived_at IS NULL;

-- Live announcements for one user, critical first, then newest.
-- name: LivePlatformAnnouncements :many
SELECT a.id, a.title, a.body, a.tone, a.audience, a.starts_at, a.ends_at
FROM platform_announcements a
WHERE a.archived_at IS NULL
  AND a.starts_at <= @now::timestamptz
  AND (a.ends_at IS NULL OR a.ends_at > @now::timestamptz)
  AND a.audience = ANY(@audiences::text[])
  AND NOT EXISTS (SELECT 1 FROM platform_announcement_dismissals d WHERE d.announcement_id = a.id AND d.user_id = @user_id)
ORDER BY (a.tone = 'critical') DESC, a.starts_at DESC, a.id DESC;

-- name: PlatformAnnouncementTone :one
SELECT tone FROM platform_announcements WHERE id = @id AND archived_at IS NULL;

-- name: DismissPlatformAnnouncement :exec
INSERT INTO platform_announcement_dismissals (announcement_id, user_id) VALUES (@announcement_id, @user_id)
ON CONFLICT DO NOTHING;

-- 5.10 Impersonation (D086) ───────────────────────────────────────────────────────────────────────────

-- Staff and owners a support admin may view the school as (run in the tenant's transaction).
-- name: PlatformTenantMembers :many
SELECT m.id, m.user_id, m.user_type, u.full_name, u.email
FROM tenant_memberships m
JOIN users u ON u.id = m.user_id
WHERE m.tenant_id = @tenant_id AND m.status = 'active' AND m.user_type IN ('owner', 'staff')
ORDER BY (m.user_type = 'owner') DESC, u.full_name;

-- name: InsertImpersonation :exec
INSERT INTO platform_impersonations (id, admin_user_id, tenant_id, membership_id, user_id, reason, minutes, code_hash, code_expires_at)
VALUES (@id, @admin_user_id, @tenant_id, @membership_id, @user_id, @reason, @minutes, @code_hash, @code_expires_at);

-- An unused, unexpired code, locked for redemption.
-- name: ImpersonationByCode :one
SELECT i.id, i.tenant_id, i.user_id, i.minutes, u.full_name AS admin_name
FROM platform_impersonations i
JOIN users u ON u.id = i.admin_user_id
WHERE i.code_hash = @code_hash AND i.started_at IS NULL AND i.code_expires_at > @now::timestamptz
FOR UPDATE OF i;

-- name: StartImpersonation :exec
UPDATE platform_impersonations SET started_at = @started_at, expires_at = @expires_at WHERE id = @id;

-- name: EndImpersonation :execrows
UPDATE platform_impersonations SET ended_at = @at WHERE id = @id AND ended_at IS NULL;

-- name: TenantImpersonations :many
SELECT i.id, i.reason, i.minutes, i.started_at, i.expires_at, i.ended_at, i.created_at,
       a.full_name AS admin_name, u.full_name AS user_name
FROM platform_impersonations i
JOIN users a ON a.id = i.admin_user_id
JOIN users u ON u.id = i.user_id
WHERE i.tenant_id = @tenant_id
ORDER BY i.created_at DESC
LIMIT 20;
