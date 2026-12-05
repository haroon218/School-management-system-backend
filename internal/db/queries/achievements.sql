-- Achievements and house points (M15, 4.10b, D069). Prefix Ach / Hp.

-- name: AchInsert :exec
INSERT INTO achievements (id, tenant_id, student_id, academic_year_id, title, category, level, position, achieved_on,
                          event_id, description, show_on_report, created_by)
VALUES (@id, @tenant_id, @student_id, @academic_year_id, @title, @category, @level, sqlc.narg(position), @achieved_on,
        sqlc.narg(event_id), sqlc.narg(description), @show_on_report, sqlc.narg(created_by));

-- name: AchUpdate :exec
UPDATE achievements SET title = @title, category = @category, level = @level, position = sqlc.narg(position),
    achieved_on = @achieved_on, event_id = sqlc.narg(event_id), description = sqlc.narg(description),
    show_on_report = @show_on_report
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AchDelete :exec
DELETE FROM achievements WHERE tenant_id = @tenant_id AND id = @id;

-- name: AchList :many
SELECT a.id, a.student_id, s.full_name AS student_name, s.admission_no, a.academic_year_id, y.name AS year_name,
       y.branch_id, a.title, a.category, a.level, COALESCE(a.position, '')::text AS position, a.achieved_on, a.event_id,
       COALESCE(ev.title, '')::text AS event_title, COALESCE(a.description, '')::text AS description, a.show_on_report,
       a.created_at
FROM achievements a
JOIN students s ON s.id = a.student_id
JOIN academic_years y ON y.id = a.academic_year_id
LEFT JOIN events ev ON ev.id = a.event_id
WHERE a.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR y.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(id)::uuid IS NULL OR a.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(student_id)::uuid IS NULL OR a.student_id = sqlc.narg(student_id)::uuid)
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR a.academic_year_id = sqlc.narg(academic_year_id)::uuid)
  AND (sqlc.narg(event_id)::uuid IS NULL OR a.event_id = sqlc.narg(event_id)::uuid)
  AND (@level::text = '' OR a.level = @level::text)
  AND (@category::text = '' OR a.category = @category::text)
  AND (@q::text = '' OR a.title ILIKE '%' || @q::text || '%' OR s.full_name ILIKE '%' || @q::text || '%')
ORDER BY a.achieved_on DESC, a.created_at DESC
LIMIT 500;

-- name: AchStudentYear :one
-- The student's enrollment (any status) in the year: an achievement belongs to a year the student was in.
SELECT y.id AS academic_year_id, y.branch_id, y.status AS year_status, s.status AS student_status
FROM enrollments en
JOIN academic_years y ON y.id = en.academic_year_id
JOIN students s ON s.id = en.student_id AND s.deleted_at IS NULL
WHERE en.tenant_id = @tenant_id AND en.student_id = @student_id AND en.academic_year_id = @academic_year_id
ORDER BY en.enrolled_on DESC
LIMIT 1;

-- name: AchEventOf :one
SELECT id, branch_id, academic_year_id FROM events WHERE tenant_id = @tenant_id AND id = @id;

-- ── House points ──

-- name: HpHouse :one
SELECT id, branch_id, name FROM houses WHERE tenant_id = @tenant_id AND id = @id;

-- name: HpStudentHouse :one
SELECT house_id FROM students WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: HpInsert :exec
INSERT INTO house_points (id, tenant_id, house_id, academic_year_id, points, reason, awarded_on, student_id, event_id, awarded_by)
VALUES (@id, @tenant_id, @house_id, @academic_year_id, @points, @reason, @awarded_on, sqlc.narg(student_id),
        sqlc.narg(event_id), sqlc.narg(awarded_by));

-- name: HpGet :one
SELECT hp.id, hp.awarded_by, hp.created_at, y.branch_id, y.status AS year_status
FROM house_points hp JOIN academic_years y ON y.id = hp.academic_year_id
WHERE hp.tenant_id = @tenant_id AND hp.id = @id;

-- name: HpDelete :exec
DELETE FROM house_points WHERE tenant_id = @tenant_id AND id = @id;

-- name: HpStandings :many
-- Every house of the branch with its points in the year (0 when none) and its current students.
SELECT h.id, h.name, h.color,
       COALESCE((SELECT sum(hp.points) FROM house_points hp WHERE hp.tenant_id = h.tenant_id AND hp.house_id = h.id
                   AND hp.academic_year_id = @academic_year_id), 0)::int AS points,
       (SELECT count(*) FROM students s WHERE s.tenant_id = h.tenant_id AND s.house_id = h.id AND s.deleted_at IS NULL
          AND s.status = 'active')::int AS students
FROM houses h
WHERE h.tenant_id = @tenant_id AND h.branch_id = @branch_id
ORDER BY points DESC, h.name;

-- name: HpLog :many
SELECT hp.id, hp.house_id, h.name AS house_name, h.color, hp.points, hp.reason, hp.awarded_on, hp.student_id,
       COALESCE(s.full_name, '')::text AS student_name, hp.event_id, COALESCE(ev.title, '')::text AS event_title,
       hp.awarded_by, COALESCE(u.full_name, '')::text AS awarded_by_name, hp.created_at
FROM house_points hp
JOIN houses h ON h.id = hp.house_id
LEFT JOIN students s ON s.id = hp.student_id
LEFT JOIN events ev ON ev.id = hp.event_id
LEFT JOIN users u ON u.id = hp.awarded_by
WHERE hp.tenant_id = @tenant_id AND hp.academic_year_id = @academic_year_id
  AND (sqlc.narg(house_id)::uuid IS NULL OR hp.house_id = sqlc.narg(house_id)::uuid)
ORDER BY hp.awarded_on DESC, hp.created_at DESC
LIMIT 200;
