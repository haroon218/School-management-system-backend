-- M06 Leave (3.1, D047). Day amounts travel as integer half-days (`*_halves`).

-- name: LeaveLockSetup :exec
-- Serialises creating the default leave types per school (two first requests would both insert them).
SELECT pg_advisory_xact_lock(hashtextextended('leave_setup:' || (sqlc.arg(tenant_id)::uuid)::text, 0));

-- name: LeaveCountTypes :one
SELECT count(*) FROM leave_types WHERE tenant_id = @tenant_id;

-- name: LeaveInsertType :exec
INSERT INTO leave_types (id, tenant_id, name, code, yearly_quota, is_paid, carry_forward_max, applies_to, is_active, sort)
VALUES (@id, @tenant_id, @name, @code, (sqlc.arg(quota_halves)::int / 2.0), @is_paid, (sqlc.arg(carry_halves)::int / 2.0), @applies_to, @is_active, @sort);

-- name: LeaveUpdateType :execrows
UPDATE leave_types SET name = @name, yearly_quota = (sqlc.arg(quota_halves)::int / 2.0), is_paid = @is_paid,
       carry_forward_max = (sqlc.arg(carry_halves)::int / 2.0), is_active = @is_active, sort = @sort
WHERE tenant_id = @tenant_id AND id = @id;

-- name: LeaveListTypes :many
SELECT id, name, code, (yearly_quota * 2)::int AS quota_halves, is_paid, (carry_forward_max * 2)::int AS carry_halves,
       applies_to, is_active, sort
FROM leave_types WHERE tenant_id = @tenant_id ORDER BY sort, name, id;

-- name: LeaveGetType :one
SELECT id, name, code, (yearly_quota * 2)::int AS quota_halves, is_paid, (carry_forward_max * 2)::int AS carry_halves,
       applies_to, is_active, sort
FROM leave_types WHERE tenant_id = @tenant_id AND id = @id;

-- name: LeaveEmployee :one
-- The employee a leave belongs to (branch for scope, user for self-service).
SELECT id, branch_id, user_id, full_name, employee_code, status, joining_date, exit_date
FROM employees WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: LeaveEmployeeByUser :one
SELECT id, branch_id, user_id, full_name, employee_code, status, joining_date, exit_date
FROM employees WHERE tenant_id = @tenant_id AND user_id = @user_id AND deleted_at IS NULL;

-- name: LeaveGetBalance :one
SELECT id, (allocated * 2)::int AS allocated_halves, (used * 2)::int AS used_halves, (carried * 2)::int AS carried_halves
FROM leave_balances WHERE tenant_id = @tenant_id AND employee_id = @employee_id AND leave_type_id = @leave_type_id AND year = @year;

-- name: LeaveLockBalance :one
SELECT id, (allocated * 2)::int AS allocated_halves, (used * 2)::int AS used_halves, (carried * 2)::int AS carried_halves
FROM leave_balances WHERE tenant_id = @tenant_id AND employee_id = @employee_id AND leave_type_id = @leave_type_id AND year = @year
FOR UPDATE;

-- name: LeaveInsertBalance :exec
INSERT INTO leave_balances (id, tenant_id, employee_id, leave_type_id, year, allocated, carried)
VALUES (@id, @tenant_id, @employee_id, @leave_type_id, @year, (sqlc.arg(allocated_halves)::int / 2.0), (sqlc.arg(carried_halves)::int / 2.0))
ON CONFLICT (employee_id, leave_type_id, year) DO NOTHING;

-- name: LeaveSetAllocated :exec
UPDATE leave_balances SET allocated = (sqlc.arg(allocated_halves)::int / 2.0), carried = (sqlc.arg(carried_halves)::int / 2.0)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: LeaveAddUsed :exec
UPDATE leave_balances SET used = used + (sqlc.arg(delta_halves)::int / 2.0) WHERE tenant_id = @tenant_id AND id = @id;

-- name: LeavePendingHalves :one
-- Days asked for in pending requests of a type and year (reserved against the balance).
SELECT COALESCE(sum(days * 2), 0)::int FROM leave_requests
WHERE tenant_id = @tenant_id AND employee_id = @employee_id AND leave_type_id = @leave_type_id
  AND status = 'pending' AND extract(year FROM from_date) = @year::int AND id <> @exclude_id;

-- name: LeaveOverlaps :one
SELECT count(*) FROM leave_requests
WHERE tenant_id = @tenant_id AND employee_id = @employee_id AND status IN ('pending', 'approved')
  AND from_date <= @to_date AND to_date >= @from_date AND id <> @exclude_id;

-- name: LeaveInsertRequest :exec
INSERT INTO leave_requests (id, tenant_id, branch_id, employee_id, leave_type_id, from_date, to_date, half_day, days, reason,
                            requested_by_user_id)
VALUES (@id, @tenant_id, @branch_id, @employee_id, @leave_type_id, @from_date, @to_date, @half_day, (sqlc.arg(days_halves)::int / 2.0),
        @reason, @requested_by);

-- name: LeaveGetRequest :one
SELECT r.id, r.branch_id, r.employee_id, r.leave_type_id, r.from_date, r.to_date, r.half_day, (r.days * 2)::int AS days_halves,
       r.reason, r.status, r.approver_id, r.decided_at, r.decision_note, r.requested_by_user_id, r.created_at,
       e.full_name AS employee_name, e.employee_code, e.user_id AS employee_user_id,
       t.name AS type_name, t.code AS type_code, t.is_paid, COALESCE(au.full_name, '')::text AS approver_name
FROM leave_requests r
JOIN employees e ON e.id = r.employee_id
JOIN leave_types t ON t.id = r.leave_type_id
LEFT JOIN users au ON au.id = r.approver_id
WHERE r.tenant_id = @tenant_id AND r.id = @id;

-- name: LeaveLockRequest :one
SELECT id FROM leave_requests WHERE tenant_id = @tenant_id AND id = @id FOR UPDATE;

-- name: LeaveDecide :exec
UPDATE leave_requests SET status = @status, approver_id = sqlc.narg(approver_id), decided_at = @decided_at,
       decision_note = sqlc.narg(decision_note)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: LeaveListRequests :many
SELECT r.id, r.branch_id, r.employee_id, r.leave_type_id, r.from_date, r.to_date, r.half_day, (r.days * 2)::int AS days_halves,
       r.reason, r.status, r.approver_id, r.decided_at, r.decision_note, r.requested_by_user_id, r.created_at,
       e.full_name AS employee_name, e.employee_code, e.user_id AS employee_user_id,
       t.name AS type_name, t.code AS type_code, t.is_paid, COALESCE(au.full_name, '')::text AS approver_name
FROM leave_requests r
JOIN employees e ON e.id = r.employee_id
JOIN leave_types t ON t.id = r.leave_type_id
LEFT JOIN users au ON au.id = r.approver_id
WHERE r.tenant_id = @tenant_id
  AND (sqlc.narg(employee_id)::uuid IS NULL OR r.employee_id = sqlc.narg(employee_id))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR r.branch_id = sqlc.narg(branch_id))
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR r.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(status)::text IS NULL OR r.status = sqlc.narg(status))
  AND (sqlc.narg(from_date)::date IS NULL OR r.to_date >= sqlc.narg(from_date))
  AND (sqlc.narg(to_date)::date IS NULL OR r.from_date <= sqlc.narg(to_date))
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL OR (r.created_at, r.id) < (sqlc.narg(cursor_ts), sqlc.narg(cursor_id)::uuid))
ORDER BY r.created_at DESC, r.id DESC
LIMIT @lim;

-- name: LeaveListBalances :many
-- Every active type for an employee and year, with the stored balance if any (types without one show the quota).
SELECT t.id AS leave_type_id, t.name, t.code, t.is_paid, (t.yearly_quota * 2)::int AS quota_halves,
       b.id AS balance_id, COALESCE((b.allocated * 2)::int, 0)::int AS allocated_halves, COALESCE((b.used * 2)::int, 0)::int AS used_halves,
       COALESCE((b.carried * 2)::int, 0)::int AS carried_halves
FROM leave_types t
LEFT JOIN leave_balances b ON b.leave_type_id = t.id AND b.employee_id = @employee_id AND b.year = @year
WHERE t.tenant_id = @tenant_id AND t.applies_to IN ('staff', 'both') AND (t.is_active OR b.id IS NOT NULL)
ORDER BY t.sort, t.name, t.id;

-- name: HrTenantZone :one
SELECT timezone FROM tenants WHERE id = @tenant_id;
