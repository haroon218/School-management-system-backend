-- M01 administration: users (memberships), invites, roles, audit log. All tenant-scoped (RLS).

-- ── Members ─────────────────────────────────────────────────────────────
-- name: ListMembers :many
SELECT m.id, m.user_id, m.user_type, m.status, m.created_at, m.joined_at,
       u.full_name, u.email, u.phone, u.last_login_at
FROM tenant_memberships m
JOIN users u ON u.id = m.user_id
WHERE m.tenant_id = @tenant_id
  AND (sqlc.narg(status)::text IS NULL OR m.status = sqlc.narg(status))
  AND (sqlc.narg(user_type)::text IS NULL OR m.user_type = sqlc.narg(user_type))
  AND (sqlc.narg(q)::text IS NULL OR u.full_name ILIKE '%' || sqlc.narg(q) || '%'
       OR u.email::text ILIKE '%' || sqlc.narg(q) || '%' OR u.phone LIKE '%' || sqlc.narg(q) || '%')
  AND (sqlc.narg(role_id)::uuid IS NULL OR EXISTS (
       SELECT 1 FROM user_roles ur WHERE ur.membership_id = m.id AND ur.role_id = sqlc.narg(role_id)))
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR EXISTS (
       SELECT 1 FROM user_roles ur WHERE ur.membership_id = m.id AND ur.branch_id = ANY(sqlc.narg(branch_ids)::uuid[])))
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL
       OR (m.created_at, m.id) < (sqlc.narg(cursor_ts)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY m.created_at DESC, m.id DESC
LIMIT @lim;

-- name: GetMember :one
SELECT m.id, m.user_id, m.user_type, m.status, m.created_at, m.joined_at,
       u.full_name, u.email, u.phone, u.last_login_at
FROM tenant_memberships m
JOIN users u ON u.id = m.user_id
WHERE m.tenant_id = @tenant_id AND m.id = @id;

-- name: GetMembershipByUser :one
SELECT id, status FROM tenant_memberships WHERE tenant_id = @tenant_id AND user_id = @user_id;

-- name: ListMemberRoles :many
SELECT ur.membership_id, ur.role_id, r.name, r.code, ur.branch_id, COALESCE(b.name, '')::text AS branch_name
FROM user_roles ur
JOIN roles r ON r.id = ur.role_id
LEFT JOIN branches b ON b.id = ur.branch_id
WHERE ur.tenant_id = @tenant_id AND ur.membership_id = ANY(@membership_ids::uuid[])
ORDER BY r.name, b.name NULLS FIRST;

-- name: InsertInvitedMembership :exec
INSERT INTO tenant_memberships (id, tenant_id, user_id, status, user_type, invited_by)
VALUES (@id, @tenant_id, @user_id, 'invited', @user_type, @invited_by);

-- name: UpdateMembershipStatus :execrows
UPDATE tenant_memberships SET status = @status WHERE tenant_id = @tenant_id AND id = @id;

-- name: ActivateInvitedMembership :one
UPDATE tenant_memberships SET status = 'active', joined_at = now()
WHERE tenant_id = @tenant_id AND user_id = @user_id AND status = 'invited'
RETURNING id;

-- name: DeleteInvitedMembership :execrows
DELETE FROM tenant_memberships WHERE tenant_id = @tenant_id AND id = @id AND status = 'invited';

-- name: DeleteMemberRoles :exec
DELETE FROM user_roles WHERE tenant_id = @tenant_id AND membership_id = @membership_id;

-- Active members holding the owner role, optionally excluding one membership.
-- name: CountActiveOwners :one
SELECT count(DISTINCT m.id)::int
FROM user_roles ur
JOIN roles r ON r.id = ur.role_id
JOIN tenant_memberships m ON m.id = ur.membership_id
WHERE ur.tenant_id = @tenant_id AND r.code = 'owner' AND m.status = 'active'
  AND (sqlc.narg(exclude_id)::uuid IS NULL OR m.id <> sqlc.narg(exclude_id)::uuid);

-- name: RevokeUserTenantRefreshTokens :exec
UPDATE refresh_tokens SET revoked_at = now()
WHERE user_id = @user_id AND tenant_id = @tenant_id AND revoked_at IS NULL;

-- ── Invites (auth_tokens, purpose = invite, meta.tenant_id) ─────────────
-- name: GetInviteToken :one
SELECT user_id, meta FROM auth_tokens
WHERE token_hash = @token_hash AND purpose = 'invite' AND used_at IS NULL AND expires_at > now();

-- name: ConsumeInviteToken :one
UPDATE auth_tokens SET used_at = now()
WHERE token_hash = @token_hash AND purpose = 'invite' AND used_at IS NULL AND expires_at > now()
RETURNING user_id, meta;

-- name: ExpireInviteTokens :exec
UPDATE auth_tokens SET used_at = now()
WHERE user_id = @user_id AND purpose = 'invite' AND used_at IS NULL AND meta->>'tenant_id' = @tenant_id::text;

-- ── Roles ───────────────────────────────────────────────────────────────
-- name: ListRoles :many
SELECT r.id, r.name, r.code, r.description, r.is_system, r.created_at,
       (SELECT count(*) FROM user_roles ur WHERE ur.role_id = r.id)::int AS member_count
FROM roles r
WHERE r.tenant_id = @tenant_id
ORDER BY r.is_system DESC, r.name;

-- name: GetRole :one
SELECT id, name, code, description, is_system FROM roles WHERE tenant_id = @tenant_id AND id = @id;

-- name: GetRolesByIDs :many
SELECT id, name, code FROM roles WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]);

-- name: ListRolePermissions :many
SELECT role_id, permission_code FROM role_permissions
WHERE tenant_id = @tenant_id AND role_id = ANY(@role_ids::uuid[]);

-- name: UpdateRole :exec
UPDATE roles SET name = @name, description = @description WHERE tenant_id = @tenant_id AND id = @id;

-- name: DeleteRolePermissions :exec
DELETE FROM role_permissions WHERE tenant_id = @tenant_id AND role_id = @role_id;

-- name: CountRoleAssignments :one
SELECT count(*)::int FROM user_roles WHERE tenant_id = @tenant_id AND role_id = @role_id;

-- name: DeleteRole :execrows
DELETE FROM roles WHERE tenant_id = @tenant_id AND id = @id AND NOT is_system;

-- name: CountBranches :one
SELECT count(*)::int FROM branches WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]) AND deleted_at IS NULL;

-- ── Audit log ───────────────────────────────────────────────────────────
-- name: ListAuditLogs :many
SELECT a.id, a.created_at, a.actor_user_id, COALESCE(u.full_name, '')::text AS actor_name, a.action, a.entity_type,
       a.entity_id, a.branch_id, a.ip, a.before, a.after, a.request_id
FROM audit_logs a
LEFT JOIN users u ON u.id = a.actor_user_id
WHERE a.tenant_id = @tenant_id
  AND (sqlc.narg(entity_type)::text IS NULL OR a.entity_type = sqlc.narg(entity_type))
  AND (sqlc.narg(entity_id)::uuid IS NULL OR a.entity_id = sqlc.narg(entity_id))
  AND (sqlc.narg(actor_id)::uuid IS NULL OR a.actor_user_id = sqlc.narg(actor_id))
  AND (sqlc.narg(action)::text IS NULL OR a.action LIKE sqlc.narg(action) || '%')
  AND (sqlc.narg(from_ts)::timestamptz IS NULL OR a.created_at >= sqlc.narg(from_ts))
  AND (sqlc.narg(to_ts)::timestamptz IS NULL OR a.created_at < sqlc.narg(to_ts))
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL
       OR (a.created_at, a.id) < (sqlc.narg(cursor_ts)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY a.created_at DESC, a.id DESC
LIMIT @lim;

-- name: IamSystemRoleID :one
SELECT id FROM roles WHERE tenant_id = @tenant_id AND code = @code AND is_system;
