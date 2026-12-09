-- M06 Staff & HR (basic employees).

-- name: ListEmployees :many
SELECT e.id, e.branch_id, e.employee_code, e.full_name, e.first_name, e.last_name, e.phone, e.email,
       e.department_id, COALESCE(d.name, '')::text AS department_name,
       e.designation_id, COALESCE(g.name, '')::text AS designation_name,
       e.employment_type, e.is_teaching, e.joining_date, e.status, e.user_id, e.photo_file_id, e.created_at
FROM employees e
LEFT JOIN departments d ON d.id = e.department_id
LEFT JOIN designations g ON g.id = e.designation_id
WHERE e.tenant_id = @tenant_id AND e.deleted_at IS NULL
  AND (sqlc.narg(branch_id)::uuid IS NULL OR e.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(department_id)::uuid IS NULL OR e.department_id = sqlc.narg(department_id)::uuid)
  AND (sqlc.narg(designation_id)::uuid IS NULL OR e.designation_id = sqlc.narg(designation_id)::uuid)
  AND (sqlc.narg(status)::text IS NULL OR e.status = sqlc.narg(status)::text)
  AND (sqlc.narg(is_teaching)::boolean IS NULL OR e.is_teaching = sqlc.narg(is_teaching)::boolean)
  AND (sqlc.narg(q)::text IS NULL OR e.full_name ILIKE '%' || sqlc.narg(q) || '%'
       OR e.employee_code ILIKE '%' || sqlc.narg(q) || '%' OR e.phone LIKE '%' || sqlc.narg(q) || '%'
       OR e.email::text ILIKE '%' || sqlc.narg(q) || '%')
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL
       OR (e.created_at, e.id) < (sqlc.narg(cursor_ts)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY e.created_at DESC, e.id DESC
LIMIT @lim;

-- name: GetEmployee :one
SELECT e.id, e.branch_id, e.user_id, e.employee_code, e.first_name, e.last_name, e.full_name, e.gender, e.dob,
       e.national_id, e.phone, e.email, e.address, e.photo_file_id,
       e.department_id, COALESCE(d.name, '')::text AS department_name,
       e.designation_id, COALESCE(g.name, '')::text AS designation_name,
       e.employment_type, e.is_teaching, e.joining_date, e.exit_date, e.status, e.qualifications,
       e.emergency_contact, e.custom_fields, e.created_at, e.updated_at,
       e.reports_to_id, COALESCE(m.full_name, '')::text AS reports_to_name
FROM employees e
LEFT JOIN departments d ON d.id = e.department_id
LEFT JOIN designations g ON g.id = e.designation_id
LEFT JOIN employees m ON m.id = e.reports_to_id
WHERE e.tenant_id = @tenant_id AND e.id = @id AND e.deleted_at IS NULL;

-- name: InsertEmployee :exec
INSERT INTO employees (id, tenant_id, branch_id, user_id, employee_code, first_name, last_name, gender, dob, national_id,
                       phone, email, address, department_id, designation_id, employment_type, is_teaching, joining_date,
                       qualifications, emergency_contact, custom_fields, created_by, reports_to_id)
VALUES (@id, @tenant_id, @branch_id, @user_id, @employee_code, @first_name, @last_name, @gender, @dob, @national_id,
        @phone, @email, @address, @department_id, @designation_id, @employment_type, @is_teaching, @joining_date,
        @qualifications, @emergency_contact, @custom_fields, @created_by, @reports_to_id);

-- name: UpdateEmployee :exec
UPDATE employees SET branch_id = @branch_id, user_id = @user_id, first_name = @first_name, last_name = @last_name,
    gender = @gender, dob = @dob, national_id = @national_id, phone = @phone, email = @email, address = @address,
    department_id = @department_id, designation_id = @designation_id, employment_type = @employment_type,
    is_teaching = @is_teaching, joining_date = @joining_date, qualifications = @qualifications,
    emergency_contact = @emergency_contact, custom_fields = @custom_fields, updated_by = @updated_by,
    reports_to_id = @reports_to_id
WHERE tenant_id = @tenant_id AND id = @id;

-- name: SetEmployeeStatus :exec
UPDATE employees SET status = @status, exit_date = @exit_date, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- Lookups used to validate references (read-only into M01/M02).
-- name: HRMembershipExists :one
SELECT EXISTS (SELECT 1 FROM tenant_memberships WHERE tenant_id = @tenant_id AND user_id = @user_id AND status <> 'invited');

-- name: HRBranchExists :one
SELECT EXISTS (SELECT 1 FROM branches WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL);

-- name: HRDepartmentExists :one
SELECT EXISTS (SELECT 1 FROM departments WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL);

-- name: HRDesignation :one
SELECT is_teaching FROM designations WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: HRLinkUser :execrows
-- Links a staff record to its login (D089). Only an unlinked record changes.
UPDATE employees SET user_id = @user_id, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id AND user_id IS NULL;

-- name: HRManagerChain :many
-- The managers above an employee (to refuse reporting lines that loop back), at most 50 levels.
WITH RECURSIVE up(id, depth) AS (
    SELECT e.reports_to_id, 1 FROM employees e WHERE e.tenant_id = @tenant_id AND e.id = @id AND e.reports_to_id IS NOT NULL
    UNION ALL
    SELECT e.reports_to_id, up.depth + 1 FROM employees e JOIN up ON e.id = up.id
    WHERE e.tenant_id = @tenant_id AND e.reports_to_id IS NOT NULL AND up.depth < 50
)
SELECT id::uuid FROM up;

-- name: HREmployeeExists :one
SELECT EXISTS (SELECT 1 FROM employees WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL);
