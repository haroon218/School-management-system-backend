-- Activities & clubs (M15, 4.9, D067).

-- name: ActYear :one
SELECT id, branch_id, name, status FROM academic_years WHERE tenant_id = @tenant_id AND id = @id;

-- name: ActEmployee :one
SELECT id, branch_id, full_name, status FROM employees WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: ActEmployeeOfUser :one
SELECT id FROM employees WHERE tenant_id = @tenant_id AND user_id = @user_id AND deleted_at IS NULL;

-- name: ActNameTaken :one
SELECT EXISTS (SELECT 1 FROM activities WHERE tenant_id = @tenant_id AND branch_id = @branch_id
               AND academic_year_id = @academic_year_id AND lower(name) = lower(@name)
               AND id <> sqlc.narg(except_id)::uuid IS NOT FALSE)::bool;

-- name: ActInsert :exec
INSERT INTO activities (id, tenant_id, branch_id, academic_year_id, name, type, description, incharge_employee_id, venue,
                        schedule, capacity, fee_minor, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @name, @type, sqlc.narg(description),
        sqlc.narg(incharge_employee_id), sqlc.narg(venue), @schedule, sqlc.narg(capacity), @fee_minor, sqlc.narg(created_by));

-- name: ActUpdate :exec
UPDATE activities SET name = @name, type = @type, description = sqlc.narg(description),
    incharge_employee_id = sqlc.narg(incharge_employee_id), venue = sqlc.narg(venue), schedule = @schedule,
    capacity = sqlc.narg(capacity), fee_minor = @fee_minor
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ActSetStatus :exec
UPDATE activities SET status = @status WHERE tenant_id = @tenant_id AND id = @id;

-- name: ActDelete :exec
DELETE FROM activities WHERE tenant_id = @tenant_id AND id = @id;

-- name: ActEverHadMembers :one
SELECT EXISTS (SELECT 1 FROM activity_members WHERE tenant_id = @tenant_id AND activity_id = @activity_id)::bool;

-- name: ActList :many
SELECT a.id, a.branch_id, a.academic_year_id, y.name AS year_name, a.name, a.type, COALESCE(a.description, '')::text AS description,
       a.incharge_employee_id, COALESCE(e.full_name, '')::text AS incharge_name, e.user_id AS incharge_user_id,
       COALESCE(a.venue, '')::text AS venue, a.schedule, a.capacity, a.fee_minor, a.status,
       (SELECT count(*) FROM activity_members m WHERE m.tenant_id = a.tenant_id AND m.activity_id = a.id
          AND m.left_on IS NULL)::int AS member_count,
       a.created_at
FROM activities a
JOIN academic_years y ON y.id = a.academic_year_id
LEFT JOIN employees e ON e.id = a.incharge_employee_id
WHERE a.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR a.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(id)::uuid IS NULL OR a.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR a.academic_year_id = sqlc.narg(academic_year_id)::uuid)
  AND (@type::text = '' OR a.type = @type::text)
  AND (@include_archived::bool OR a.status = 'active')
  AND (sqlc.narg(incharge_user_id)::uuid IS NULL OR e.user_id = sqlc.narg(incharge_user_id)::uuid)
  AND (@q::text = '' OR a.name ILIKE '%' || @q::text || '%' OR COALESCE(e.full_name, '') ILIKE '%' || @q::text || '%')
ORDER BY a.status, a.name
LIMIT 500;

-- ── Members ──

-- name: ActEnrollment :one
-- The student's active enrollment in the year at the branch.
SELECT s.id AS student_id, s.full_name, s.admission_no, s.status AS student_status,
       (c.name || COALESCE(' ' || sec.name, ''))::text AS class_name
FROM enrollments en
JOIN students s ON s.id = en.student_id AND s.deleted_at IS NULL
JOIN classes c ON c.id = en.class_id
LEFT JOIN sections sec ON sec.id = en.section_id
WHERE en.tenant_id = @tenant_id AND en.student_id = @student_id AND en.academic_year_id = @academic_year_id
  AND en.status = 'active' AND c.branch_id = @branch_id;

-- name: ActIsMember :one
SELECT EXISTS (SELECT 1 FROM activity_members WHERE tenant_id = @tenant_id AND activity_id = @activity_id
               AND student_id = @student_id AND left_on IS NULL)::bool;

-- name: ActWasBilled :one
SELECT EXISTS (SELECT 1 FROM activity_members WHERE tenant_id = @tenant_id AND activity_id = @activity_id
               AND student_id = @student_id AND invoice_id IS NOT NULL)::bool;

-- name: ActInsertMember :exec
INSERT INTO activity_members (id, tenant_id, activity_id, student_id, role, joined_on, invoice_id, added_by)
VALUES (@id, @tenant_id, @activity_id, @student_id, sqlc.narg(role), @joined_on, sqlc.narg(invoice_id), sqlc.narg(added_by));

-- name: ActMember :one
SELECT id, activity_id, student_id, joined_on, left_on, invoice_id FROM activity_members
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ActSetRole :exec
UPDATE activity_members SET role = sqlc.narg(role) WHERE tenant_id = @tenant_id AND id = @id;

-- name: ActLeave :exec
UPDATE activity_members SET left_on = @left_on WHERE tenant_id = @tenant_id AND id = @id;

-- name: ActDeleteMember :exec
DELETE FROM activity_members WHERE tenant_id = @tenant_id AND id = @id;

-- name: ActMembers :many
SELECT m.id, m.activity_id, m.student_id, s.full_name AS student_name, s.admission_no,
       COALESCE((SELECT c.name || COALESCE(' ' || sec.name, '') FROM enrollments en
                 JOIN classes c ON c.id = en.class_id
                 LEFT JOIN sections sec ON sec.id = en.section_id
                 WHERE en.tenant_id = m.tenant_id AND en.student_id = m.student_id AND en.status = 'active'
                 ORDER BY en.enrolled_on DESC LIMIT 1), '')::text AS class_name,
       COALESCE(m.role, '')::text AS role, m.joined_on, m.left_on, m.invoice_id, COALESCE(i.number, '')::text AS invoice_no
FROM activity_members m
JOIN students s ON s.id = m.student_id
LEFT JOIN invoices i ON i.id = m.invoice_id
WHERE m.tenant_id = @tenant_id AND m.activity_id = @activity_id AND (@include_former::bool OR m.left_on IS NULL)
ORDER BY m.left_on NULLS FIRST, s.full_name;

-- name: ActStudentActivities :many
-- A student's current memberships (with the activity) in active activities.
SELECT a.id, a.name, a.type, COALESCE(a.venue, '')::text AS venue, a.schedule, COALESCE(e.full_name, '')::text AS incharge_name,
       y.name AS year_name, COALESCE(m.role, '')::text AS role, m.joined_on, m.id AS member_id
FROM activity_members m
JOIN activities a ON a.id = m.activity_id
JOIN academic_years y ON y.id = a.academic_year_id
LEFT JOIN employees e ON e.id = a.incharge_employee_id
WHERE m.tenant_id = @tenant_id AND m.student_id = @student_id AND m.left_on IS NULL AND a.status = 'active'
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR a.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY a.name;

-- name: ActGuardianOf :one
SELECT EXISTS (SELECT 1 FROM student_guardians sg JOIN guardians g ON g.id = sg.guardian_id
               JOIN tenant_memberships tm ON tm.tenant_id = g.tenant_id AND tm.user_id = g.user_id AND tm.status = 'active'
               WHERE sg.tenant_id = @tenant_id AND sg.student_id = @student_id AND g.user_id = @user_id)::bool;

-- name: ActTenantZone :one
SELECT timezone FROM tenants WHERE id = @id;
