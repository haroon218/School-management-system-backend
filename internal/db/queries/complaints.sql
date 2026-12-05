-- Complaints and grievances (M20, 4.6, D064).

-- name: CmInsert :exec
INSERT INTO complaints (id, tenant_id, branch_id, complaint_no, source, raised_by_user_id, raised_by_name, raised_by_phone,
                        student_id, category, subject, description, priority, assigned_to, created_by, created_at)
VALUES (@id, @tenant_id, @branch_id, @complaint_no, @source, sqlc.narg(raised_by_user_id), @raised_by_name,
        sqlc.narg(raised_by_phone), sqlc.narg(student_id), @category, @subject, @description, @priority,
        sqlc.narg(assigned_to), sqlc.narg(created_by), @created_at);

-- name: CmTriage :exec
UPDATE complaints SET category = @category, priority = @priority, assigned_to = sqlc.narg(assigned_to)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: CmSetStatus :exec
UPDATE complaints SET status = @status, resolution = sqlc.narg(resolution), resolved_at = sqlc.narg(resolved_at),
    closed_at = sqlc.narg(closed_at)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: CmInsertUpdate :exec
INSERT INTO complaint_updates (id, tenant_id, complaint_id, author_user_id, author_name, from_status, to_status, note,
                               internal, created_at)
VALUES (@id, @tenant_id, @complaint_id, sqlc.narg(author_user_id), @author_name, sqlc.narg(from_status),
        sqlc.narg(to_status), sqlc.narg(note), @internal, @created_at);

-- name: CmUpdates :many
SELECT id, author_user_id, author_name, COALESCE(from_status, '')::text AS from_status,
       COALESCE(to_status, '')::text AS to_status, COALESCE(note, '')::text AS note, internal, created_at
FROM complaint_updates
WHERE tenant_id = @tenant_id AND complaint_id = @complaint_id AND (@with_internal::bool OR NOT internal)
ORDER BY created_at, id;

-- name: CmGet :one
SELECT c.id, c.branch_id, c.complaint_no, c.source, c.raised_by_user_id, c.raised_by_name,
       COALESCE(c.raised_by_phone, '')::text AS raised_by_phone, c.student_id,
       COALESCE(s.full_name, '')::text AS student_name, COALESCE(s.admission_no, '')::text AS admission_no,
       c.category, c.subject, c.description, c.priority, c.status, c.assigned_to,
       COALESCE(e.full_name, '')::text AS assigned_name, COALESCE(c.resolution, '')::text AS resolution,
       c.resolved_at, c.closed_at, c.created_at, c.updated_at
FROM complaints c
LEFT JOIN students s ON s.id = c.student_id
LEFT JOIN employees e ON e.id = c.assigned_to
WHERE c.tenant_id = @tenant_id AND c.id = @id;

-- name: CmList :many
SELECT c.id, c.branch_id, c.complaint_no, c.source, c.raised_by_user_id, c.raised_by_name,
       COALESCE(c.raised_by_phone, '')::text AS raised_by_phone, c.student_id,
       COALESCE(s.full_name, '')::text AS student_name, COALESCE(s.admission_no, '')::text AS admission_no,
       c.category, c.subject, c.description, c.priority, c.status, c.assigned_to,
       COALESCE(e.full_name, '')::text AS assigned_name, COALESCE(c.resolution, '')::text AS resolution,
       c.resolved_at, c.closed_at, c.created_at, c.updated_at
FROM complaints c
LEFT JOIN students s ON s.id = c.student_id
LEFT JOIN employees e ON e.id = c.assigned_to
WHERE c.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR c.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(raised_by)::uuid IS NULL OR c.raised_by_user_id = sqlc.narg(raised_by)::uuid)
  AND (sqlc.narg(assigned_to)::uuid IS NULL OR c.assigned_to = sqlc.narg(assigned_to)::uuid)
  AND (sqlc.narg(student_id)::uuid IS NULL OR c.student_id = sqlc.narg(student_id)::uuid)
  AND (@status::text = '' OR c.status = @status::text OR (@status::text = 'active' AND c.status IN ('open','in_progress')))
  AND (@category::text = '' OR c.category = @category::text)
  AND (@priority::text = '' OR c.priority = @priority::text)
  AND (@q::text = '' OR c.subject ILIKE '%' || @q::text || '%' OR c.complaint_no ILIKE '%' || @q::text || '%'
       OR c.raised_by_name ILIKE '%' || @q::text || '%' OR s.full_name ILIKE '%' || @q::text || '%')
ORDER BY (c.status IN ('open','in_progress')) DESC,
         CASE c.priority WHEN 'urgent' THEN 0 WHEN 'high' THEN 1 WHEN 'normal' THEN 2 ELSE 3 END,
         c.created_at DESC, c.id DESC
LIMIT 500;

-- name: CmSummary :one
SELECT count(*) FILTER (WHERE status = 'open')::int AS open,
       count(*) FILTER (WHERE status = 'in_progress')::int AS in_progress,
       count(*) FILTER (WHERE status IN ('open','in_progress') AND priority IN ('high','urgent'))::int AS high_priority,
       count(*) FILTER (WHERE status IN ('open','in_progress') AND assigned_to IS NULL)::int AS unassigned,
       count(*) FILTER (WHERE status = 'resolved' AND resolved_at >= @since)::int AS resolved_recently
FROM complaints
WHERE tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]));

-- name: CmGuardianName :one
-- The guardian record of a portal user who is linked to the student (empty when they aren't).
SELECT g.full_name, g.phone FROM guardians g
JOIN student_guardians sg ON sg.guardian_id = g.id AND sg.tenant_id = g.tenant_id
WHERE g.tenant_id = @tenant_id AND g.user_id = @user_id AND sg.student_id = @student_id
LIMIT 1;

-- name: CmUserName :one
SELECT full_name FROM users WHERE id = @id;

-- name: CmEmployeeOfUser :one
SELECT id FROM employees WHERE tenant_id = @tenant_id AND user_id = @user_id AND deleted_at IS NULL LIMIT 1;
