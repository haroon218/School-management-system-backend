-- M01 Identity & Access queries.

-- name: GetUserByEmail :one
SELECT id, email, phone, password_hash, full_name, avatar_file_id, status, failed_login_count, locked_until
FROM users
WHERE email = @email AND deleted_at IS NULL;

-- name: GetUserByPhone :one
SELECT id, email, phone, password_hash, full_name, avatar_file_id, status, failed_login_count, locked_until
FROM users
WHERE phone = @phone AND deleted_at IS NULL;

-- name: GetUserByID :one
SELECT id, email, phone, password_hash, full_name, avatar_file_id, status, failed_login_count, locked_until
FROM users
WHERE id = @id AND deleted_at IS NULL;

-- name: RecordLoginFailure :exec
UPDATE users
SET failed_login_count = failed_login_count + 1,
    locked_until = CASE WHEN failed_login_count + 1 >= @max_attempts::int THEN @lock_until::timestamptz ELSE locked_until END
WHERE id = @id;

-- name: RecordLoginSuccess :exec
UPDATE users SET failed_login_count = 0, locked_until = NULL, last_login_at = now() WHERE id = @id;

-- name: UpdateUserPassword :exec
UPDATE users SET password_hash = @password_hash, failed_login_count = 0, locked_until = NULL WHERE id = @id;

-- name: EmailExists :one
SELECT EXISTS (SELECT 1 FROM users WHERE email = @email AND deleted_at IS NULL);

-- name: InsertUser :exec
INSERT INTO users (id, email, phone, password_hash, full_name, status, email_verified_at)
VALUES (@id, @email, @phone, @password_hash, @full_name, 'active', NULL);

-- name: IsPlatformAdmin :one
SELECT EXISTS (SELECT 1 FROM platform_admins WHERE user_id = @user_id);

-- Requires app.user_id (self_access policy) — lists memberships across tenants.
-- name: ListUserMemberships :many
SELECT m.id, m.tenant_id, m.user_type, t.slug, t.name
FROM tenant_memberships m
JOIN tenants t ON t.id = m.tenant_id
WHERE m.user_id = @user_id AND m.status = 'active'
  AND t.deleted_at IS NULL AND t.status NOT IN ('cancelled', 'purged')
ORDER BY m.joined_at NULLS LAST, m.created_at;

-- name: GetActiveMembership :one
SELECT id, tenant_id, user_id, user_type, employee_id, guardian_id, student_id
FROM tenant_memberships
WHERE tenant_id = @tenant_id AND user_id = @user_id AND status = 'active';

-- name: InsertMembership :exec
INSERT INTO tenant_memberships (id, tenant_id, user_id, status, user_type, joined_at)
VALUES (@id, @tenant_id, @user_id, @status, @user_type, @joined_at);

-- name: ListMembershipPermissions :many
SELECT DISTINCT rp.permission_code::text
FROM user_roles ur
JOIN role_permissions rp ON rp.role_id = ur.role_id
WHERE ur.tenant_id = @tenant_id AND ur.membership_id = @membership_id;

-- name: ListMembershipBranchScopes :many
SELECT branch_id FROM user_roles WHERE tenant_id = @tenant_id AND membership_id = @membership_id;

-- name: InsertRole :exec
INSERT INTO roles (id, tenant_id, name, code, description, is_system)
VALUES (@id, @tenant_id, @name, @code, @description, @is_system);

-- name: InsertRolePermissions :exec
INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT @tenant_id, @role_id, unnest(@codes::text[]);

-- name: InsertUserRole :exec
INSERT INTO user_roles (id, tenant_id, membership_id, role_id, branch_id)
VALUES (@id, @tenant_id, @membership_id, @role_id, @branch_id);

-- name: UpsertPermissions :exec
INSERT INTO permissions (code, module, description, deprecated)
SELECT unnest(@codes::text[]), unnest(@modules::text[]), unnest(@descriptions::text[]), unnest(@deprecated::bool[])
ON CONFLICT (code) DO UPDATE
SET module = EXCLUDED.module, description = EXCLUDED.description, deprecated = EXCLUDED.deprecated;

-- ── Refresh tokens ───────────────────────────────────────────────────────
-- name: InsertRefreshToken :exec
INSERT INTO refresh_tokens (id, user_id, tenant_id, token_hash, family_id, parent_id, user_agent, ip, expires_at)
VALUES (@id, @user_id, @tenant_id, @token_hash, @family_id, @parent_id, @user_agent, @ip, @expires_at);

-- name: GetRefreshTokenByHash :one
SELECT id, user_id, tenant_id, family_id, expires_at, revoked_at
FROM refresh_tokens
WHERE token_hash = @token_hash;

-- name: RevokeRefreshToken :execrows
UPDATE refresh_tokens SET revoked_at = now(), replaced_by = @replaced_by
WHERE id = @id AND revoked_at IS NULL;

-- name: RevokeRefreshFamily :exec
UPDATE refresh_tokens SET revoked_at = now() WHERE family_id = @family_id AND revoked_at IS NULL;

-- name: RevokeUserRefreshTokens :exec
UPDATE refresh_tokens SET revoked_at = now() WHERE user_id = @user_id AND revoked_at IS NULL;

-- ── One-time auth tokens (password reset, invite …) ──────────────────────
-- name: InsertAuthToken :exec
INSERT INTO auth_tokens (id, user_id, purpose, token_hash, meta, expires_at)
VALUES (@id, @user_id, @purpose, @token_hash, @meta, @expires_at);

-- name: ConsumeAuthToken :one
UPDATE auth_tokens SET used_at = now()
WHERE token_hash = @token_hash AND purpose = @purpose AND used_at IS NULL AND expires_at > now()
RETURNING user_id;

-- ── /me ─────────────────────────────────────────────────────────────────
-- name: GetTenantSummary :one
SELECT id, slug, name, currency, locale, timezone, brand_hue, status, trial_ends_at
FROM tenants WHERE id = @id AND deleted_at IS NULL;

-- name: ListBranchesSummary :many
SELECT id, name, code, is_main FROM branches
WHERE tenant_id = @tenant_id AND deleted_at IS NULL AND status = 'active'
ORDER BY is_main DESC, name;

-- name: ListAcademicYearsSummary :many
SELECT id, branch_id, name, status, start_date, end_date FROM academic_years
WHERE tenant_id = @tenant_id
ORDER BY start_date DESC;
