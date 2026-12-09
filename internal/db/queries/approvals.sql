-- Approval workflows (H1, D104).

-- name: ApWorkflows :many
SELECT * FROM approval_workflows WHERE tenant_id = @tenant_id ORDER BY request_type, position, created_at;

-- name: ApWorkflowsOfType :many
SELECT * FROM approval_workflows
WHERE tenant_id = @tenant_id AND request_type = @request_type AND is_active
ORDER BY position, created_at;

-- name: ApWorkflow :one
SELECT * FROM approval_workflows WHERE tenant_id = @tenant_id AND id = @id;

-- name: ApWorkflowCount :one
SELECT count(*) FROM approval_workflows WHERE tenant_id = @tenant_id;

-- name: ApInsertWorkflow :exec
INSERT INTO approval_workflows (id, tenant_id, request_type, name, position, is_active, conditions, steps,
    escalate_after_days, escalate_role_id, created_by, updated_by)
VALUES (@id, @tenant_id, @request_type, @name, @position, @is_active, @conditions, @steps,
    sqlc.narg(escalate_after_days), sqlc.narg(escalate_role_id), @created_by, @created_by);

-- name: ApUpdateWorkflow :exec
UPDATE approval_workflows SET request_type = @request_type, name = @name, position = @position, is_active = @is_active,
    conditions = @conditions, steps = @steps, escalate_after_days = sqlc.narg(escalate_after_days),
    escalate_role_id = sqlc.narg(escalate_role_id), updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ApDeleteWorkflow :execrows
DELETE FROM approval_workflows WHERE tenant_id = @tenant_id AND id = @id;

-- name: ApRoleExists :one
SELECT EXISTS (SELECT 1 FROM roles WHERE tenant_id = @tenant_id AND id = @id AND code NOT IN ('parent','student'));

-- name: ApActiveUser :one
SELECT u.id, u.full_name, COALESCE(u.email::text, '')::text AS email
FROM tenant_memberships m JOIN users u ON u.id = m.user_id
WHERE m.tenant_id = @tenant_id AND m.user_id = @user_id AND m.status = 'active' AND u.status = 'active'
  AND m.user_type IN ('owner', 'staff');

-- name: ApRoleUsers :many
SELECT DISTINCT u.id, u.full_name, COALESCE(u.email::text, '')::text AS email
FROM user_roles ur
JOIN tenant_memberships m ON m.id = ur.membership_id
JOIN users u ON u.id = m.user_id
WHERE ur.tenant_id = @tenant_id AND ur.role_id = @role_id AND m.status = 'active' AND u.status = 'active'
  AND (ur.branch_id IS NULL OR sqlc.narg(branch_id)::uuid IS NULL OR ur.branch_id = sqlc.narg(branch_id)::uuid);

-- name: ApPermUsers :many
SELECT DISTINCT u.id, u.full_name, COALESCE(u.email::text, '')::text AS email
FROM user_roles ur
JOIN role_permissions rp ON rp.role_id = ur.role_id AND rp.permission_code = @perm
JOIN tenant_memberships m ON m.id = ur.membership_id
JOIN users u ON u.id = m.user_id
WHERE ur.tenant_id = @tenant_id AND m.status = 'active' AND u.status = 'active'
  AND (ur.branch_id IS NULL OR sqlc.narg(branch_id)::uuid IS NULL OR ur.branch_id = sqlc.narg(branch_id)::uuid);

-- name: ApOwners :many
SELECT u.id, u.full_name, COALESCE(u.email::text, '')::text AS email
FROM tenant_memberships m JOIN users u ON u.id = m.user_id
WHERE m.tenant_id = @tenant_id AND m.user_type = 'owner' AND m.status = 'active' AND u.status = 'active';

-- name: ApManager :one
SELECT u.id, u.full_name, COALESCE(u.email::text, '')::text AS email
FROM employees e
JOIN employees mgr ON mgr.id = e.reports_to_id AND mgr.deleted_at IS NULL
JOIN users u ON u.id = mgr.user_id
JOIN tenant_memberships m ON m.user_id = u.id AND m.tenant_id = e.tenant_id
WHERE e.tenant_id = @tenant_id AND e.id = @employee_id AND m.status = 'active' AND u.status = 'active';

-- name: ApEmployeeOfUser :one
SELECT id, department_id FROM employees
WHERE tenant_id = @tenant_id AND user_id = @user_id AND deleted_at IS NULL;

-- name: ApUserNames :many
SELECT id, full_name FROM users WHERE id = ANY(@ids::uuid[]);

-- name: ApRoleNames :many
SELECT id, name FROM roles WHERE tenant_id = @tenant_id;

-- name: ApLivePending :one
SELECT * FROM approval_requests
WHERE tenant_id = @tenant_id AND request_type = @request_type AND subject_id = @subject_id AND status = 'pending'
FOR UPDATE;

-- name: ApLatestOfSubject :one
SELECT * FROM approval_requests
WHERE tenant_id = @tenant_id AND request_type = @request_type AND subject_id = @subject_id
ORDER BY created_at DESC LIMIT 1;

-- name: ApRequest :one
SELECT * FROM approval_requests WHERE tenant_id = @tenant_id AND id = @id;

-- name: ApLockRequest :one
SELECT * FROM approval_requests WHERE tenant_id = @tenant_id AND id = @id FOR UPDATE;

-- name: ApInsertRequest :exec
INSERT INTO approval_requests (id, tenant_id, request_type, subject_id, branch_id, workflow_id, workflow_name, title,
    amount_minor, days_halves, department_id, requested_by, requester_employee_id, link, approve_perm, steps,
    escalate_after_days, escalate_role_id, step_started_at)
VALUES (@id, @tenant_id, @request_type, @subject_id, sqlc.narg(branch_id), sqlc.narg(workflow_id), @workflow_name,
    @title, sqlc.narg(amount_minor), sqlc.narg(days_halves), sqlc.narg(department_id), sqlc.narg(requested_by),
    sqlc.narg(requester_employee_id), @link, @approve_perm, @steps, sqlc.narg(escalate_after_days),
    sqlc.narg(escalate_role_id), @step_started_at);

-- name: ApAdvance :exec
UPDATE approval_requests SET current_step = current_step + 1, step_started_at = @now, escalated_at = NULL
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ApClose :exec
UPDATE approval_requests SET status = @status, decided_at = @now WHERE tenant_id = @tenant_id AND id = @id;

-- name: ApMarkEscalated :exec
UPDATE approval_requests SET escalated_at = @now WHERE tenant_id = @tenant_id AND id = @id;

-- name: ApInsertAction :exec
INSERT INTO approval_actions (id, tenant_id, request_id, step, action, actor_id, on_behalf_of, via, note)
VALUES (@id, @tenant_id, @request_id, @step, @action, sqlc.narg(actor_id), sqlc.narg(on_behalf_of), @via, @note);

-- name: ApActions :many
SELECT a.*, COALESCE(u.full_name, '')::text AS actor_name, COALESCE(b.full_name, '')::text AS behalf_name
FROM approval_actions a
LEFT JOIN users u ON u.id = a.actor_id
LEFT JOIN users b ON b.id = a.on_behalf_of
WHERE a.tenant_id = @tenant_id AND a.request_id = ANY(@request_ids::uuid[])
ORDER BY a.created_at, a.id;

-- name: ApPending :many
SELECT r.*, COALESCE(u.full_name, '')::text AS requester_name, COALESCE(b.name, '')::text AS branch_name
FROM approval_requests r
LEFT JOIN users u ON u.id = r.requested_by
LEFT JOIN branches b ON b.id = r.branch_id
WHERE r.tenant_id = @tenant_id AND r.status = 'pending'
ORDER BY r.created_at
LIMIT 1000;

-- name: ApList :many
SELECT r.*, COALESCE(u.full_name, '')::text AS requester_name, COALESCE(b.name, '')::text AS branch_name
FROM approval_requests r
LEFT JOIN users u ON u.id = r.requested_by
LEFT JOIN branches b ON b.id = r.branch_id
WHERE r.tenant_id = @tenant_id
  AND (sqlc.narg(status)::text IS NULL OR r.status = sqlc.narg(status)::text)
  AND (sqlc.narg(request_type)::text IS NULL OR r.request_type = sqlc.narg(request_type)::text)
  AND (sqlc.narg(requested_by)::uuid IS NULL OR r.requested_by = sqlc.narg(requested_by)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR r.branch_id IS NULL OR r.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY r.created_at DESC
LIMIT 300;

-- name: ApRequestRow :one
SELECT r.*, COALESCE(u.full_name, '')::text AS requester_name, COALESCE(b.name, '')::text AS branch_name
FROM approval_requests r
LEFT JOIN users u ON u.id = r.requested_by
LEFT JOIN branches b ON b.id = r.branch_id
WHERE r.tenant_id = @tenant_id AND r.id = @id;

-- name: ApActiveDelegations :many
SELECT d.*, COALESCE(u.full_name, '')::text AS user_name, COALESCE(dl.full_name, '')::text AS delegate_name
FROM approval_delegations d
LEFT JOIN users u ON u.id = d.user_id
LEFT JOIN users dl ON dl.id = d.delegate_id
WHERE d.tenant_id = @tenant_id AND @today::date BETWEEN d.starts_on AND d.ends_on;

-- name: ApDelegations :many
SELECT d.*, COALESCE(u.full_name, '')::text AS user_name, COALESCE(dl.full_name, '')::text AS delegate_name
FROM approval_delegations d
LEFT JOIN users u ON u.id = d.user_id
LEFT JOIN users dl ON dl.id = d.delegate_id
WHERE d.tenant_id = @tenant_id AND d.ends_on >= @from_date::date
  AND (sqlc.narg(user_id)::uuid IS NULL OR d.user_id = sqlc.narg(user_id)::uuid OR d.delegate_id = sqlc.narg(user_id)::uuid)
ORDER BY d.starts_on, d.created_at;

-- name: ApDelegation :one
SELECT * FROM approval_delegations WHERE tenant_id = @tenant_id AND id = @id;

-- name: ApOverlappingDelegation :one
SELECT EXISTS (SELECT 1 FROM approval_delegations
    WHERE tenant_id = @tenant_id AND user_id = @user_id AND starts_on <= @ends_on AND ends_on >= @starts_on);

-- name: ApInsertDelegation :exec
INSERT INTO approval_delegations (id, tenant_id, user_id, delegate_id, starts_on, ends_on, note, created_by)
VALUES (@id, @tenant_id, @user_id, @delegate_id, @starts_on, @ends_on, @note, @created_by);

-- name: ApDeleteDelegation :execrows
DELETE FROM approval_delegations WHERE tenant_id = @tenant_id AND id = @id;

-- name: ApStaffUsers :many
SELECT u.id, u.full_name, COALESCE(u.email::text, '')::text AS email
FROM tenant_memberships m JOIN users u ON u.id = m.user_id
WHERE m.tenant_id = @tenant_id AND m.status = 'active' AND u.status = 'active' AND m.user_type IN ('owner', 'staff')
ORDER BY u.full_name;

-- name: ApLiveTenants :many
SELECT id, timezone FROM tenants WHERE deleted_at IS NULL AND status IN ('trial', 'active', 'past_due');

-- name: ApTenantZone :one
SELECT timezone FROM tenants WHERE id = @id;

-- name: ApEmployeeDept :one
SELECT department_id FROM employees WHERE tenant_id = @tenant_id AND id = @id;
