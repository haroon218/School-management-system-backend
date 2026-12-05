-- Student welfare (M21): discipline and behaviour points (4.8, D066).

-- ── Incidents ──

-- name: DcInsertIncident :exec
INSERT INTO discipline_incidents (id, tenant_id, branch_id, student_id, occurred_at, category, severity, location,
                                  description, witnesses, reported_by)
VALUES (@id, @tenant_id, @branch_id, @student_id, @occurred_at, @category, @severity, sqlc.narg(location),
        @description, sqlc.narg(witnesses), sqlc.narg(reported_by));

-- name: DcUpdateIncident :exec
UPDATE discipline_incidents SET occurred_at = @occurred_at, category = @category, severity = @severity,
    location = sqlc.narg(location), description = @description, witnesses = sqlc.narg(witnesses)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: DcSetStatus :exec
UPDATE discipline_incidents SET status = @status, resolution = sqlc.narg(resolution),
    resolved_at = sqlc.narg(resolved_at), resolved_by = sqlc.narg(resolved_by)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: DcMarkNotified :exec
UPDATE discipline_incidents SET guardian_notified_at = @notified_at, notified_by = sqlc.narg(notified_by)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: DcDeleteIncident :exec
DELETE FROM discipline_incidents WHERE tenant_id = @tenant_id AND id = @id;

-- name: DcIncidents :many
SELECT i.id, i.branch_id, i.student_id, s.full_name AS student_name, s.admission_no,
       COALESCE((SELECT c.name || COALESCE(' ' || sec.name, '') FROM enrollments en
                 JOIN classes c ON c.id = en.class_id
                 LEFT JOIN sections sec ON sec.id = en.section_id
                 WHERE en.tenant_id = s.tenant_id AND en.student_id = s.id AND en.status = 'active'
                 ORDER BY en.enrolled_on DESC LIMIT 1), '')::text AS class_name,
       i.occurred_at, i.category, i.severity, COALESCE(i.location, '')::text AS location, i.description,
       COALESCE(i.witnesses, '')::text AS witnesses, i.status, COALESCE(i.resolution, '')::text AS resolution,
       i.resolved_at, i.guardian_notified_at, i.reported_by, COALESCE(u.full_name, '')::text AS reported_by_name,
       (SELECT count(*) FROM discipline_actions a WHERE a.tenant_id = i.tenant_id AND a.incident_id = i.id)::int AS action_count,
       i.created_at
FROM discipline_incidents i
JOIN students s ON s.id = i.student_id
LEFT JOIN users u ON u.id = i.reported_by
WHERE i.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR i.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(id)::uuid IS NULL OR i.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(student_id)::uuid IS NULL OR i.student_id = sqlc.narg(student_id)::uuid)
  AND (sqlc.narg(reported_by)::uuid IS NULL OR i.reported_by = sqlc.narg(reported_by)::uuid)
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR i.occurred_at >= sqlc.narg(from_at)::timestamptz)
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR i.occurred_at < sqlc.narg(to_at)::timestamptz)
  AND (@status::text = '' OR i.status = @status::text)
  AND (@severity::text = '' OR i.severity = @severity::text)
  AND (@category::text = '' OR i.category = @category::text)
  AND (NOT @notified_only::bool OR i.guardian_notified_at IS NOT NULL)
  AND (@q::text = '' OR s.full_name ILIKE '%' || @q::text || '%' OR s.admission_no ILIKE '%' || @q::text || '%'
       OR i.description ILIKE '%' || @q::text || '%')
ORDER BY i.occurred_at DESC, i.id DESC
LIMIT 500;

-- ── Actions ──

-- name: DcActions :many
SELECT a.id, a.incident_id, a.action, COALESCE(a.details, '')::text AS details, a.starts_on, a.ends_on,
       COALESCE(u.full_name, '')::text AS taken_by_name, a.created_at
FROM discipline_actions a
LEFT JOIN users u ON u.id = a.taken_by
WHERE a.tenant_id = @tenant_id AND a.incident_id = ANY(@incident_ids::uuid[])
ORDER BY a.created_at, a.id;

-- name: DcInsertAction :exec
INSERT INTO discipline_actions (id, tenant_id, incident_id, action, details, starts_on, ends_on, taken_by)
VALUES (@id, @tenant_id, @incident_id, @action, sqlc.narg(details), sqlc.narg(starts_on), sqlc.narg(ends_on),
        sqlc.narg(taken_by));

-- name: DcAction :one
SELECT id, incident_id FROM discipline_actions WHERE tenant_id = @tenant_id AND id = @id;

-- name: DcDeleteAction :exec
DELETE FROM discipline_actions WHERE tenant_id = @tenant_id AND id = @id;

-- ── Behaviour points ──

-- name: DcInsertPoints :exec
INSERT INTO behaviour_points (id, tenant_id, branch_id, student_id, points, reason, awarded_on, awarded_by)
VALUES (@id, @tenant_id, @branch_id, @student_id, @points, @reason, @awarded_on, sqlc.narg(awarded_by));

-- name: DcPointsEntry :one
SELECT id, branch_id, student_id, points, awarded_by, created_at
FROM behaviour_points WHERE tenant_id = @tenant_id AND id = @id;

-- name: DcDeletePoints :exec
DELETE FROM behaviour_points WHERE tenant_id = @tenant_id AND id = @id;

-- name: DcPoints :many
SELECT bp.id, bp.branch_id, bp.student_id, s.full_name AS student_name, s.admission_no, bp.points, bp.reason,
       bp.awarded_on, bp.awarded_by, COALESCE(u.full_name, '')::text AS awarded_by_name, bp.created_at
FROM behaviour_points bp
JOIN students s ON s.id = bp.student_id
LEFT JOIN users u ON u.id = bp.awarded_by
WHERE bp.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR bp.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(student_id)::uuid IS NULL OR bp.student_id = sqlc.narg(student_id)::uuid)
  AND (sqlc.narg(from_on)::date IS NULL OR bp.awarded_on >= sqlc.narg(from_on)::date)
  AND (sqlc.narg(to_on)::date IS NULL OR bp.awarded_on <= sqlc.narg(to_on)::date)
  AND (sqlc.narg(class_id)::uuid IS NULL OR sqlc.narg(section_id)::uuid IS NOT NULL OR EXISTS (
        SELECT 1 FROM enrollments en WHERE en.tenant_id = bp.tenant_id AND en.student_id = bp.student_id
          AND en.status = 'active' AND en.class_id = sqlc.narg(class_id)::uuid))
  AND (sqlc.narg(section_id)::uuid IS NULL OR EXISTS (
        SELECT 1 FROM enrollments en WHERE en.tenant_id = bp.tenant_id AND en.student_id = bp.student_id
          AND en.status = 'active' AND en.section_id = sqlc.narg(section_id)::uuid))
ORDER BY bp.awarded_on DESC, bp.created_at DESC
LIMIT 500;

-- name: DcBoard :many
-- Points per current student of a class or section (students with none show 0).
SELECT s.id AS student_id, s.full_name, s.admission_no, c.name AS class_name, COALESCE(sec.name, '')::text AS section_name,
       COALESCE(SUM(bp.points) FILTER (WHERE bp.points > 0), 0)::int AS merits,
       COALESCE(-SUM(bp.points) FILTER (WHERE bp.points < 0), 0)::int AS demerits,
       COALESCE(SUM(bp.points), 0)::int AS net
FROM enrollments en
JOIN students s ON s.id = en.student_id AND s.deleted_at IS NULL AND s.status = 'active'
JOIN classes c ON c.id = en.class_id
LEFT JOIN sections sec ON sec.id = en.section_id
LEFT JOIN behaviour_points bp ON bp.tenant_id = en.tenant_id AND bp.student_id = s.id
     AND (sqlc.narg(from_on)::date IS NULL OR bp.awarded_on >= sqlc.narg(from_on)::date)
     AND (sqlc.narg(to_on)::date IS NULL OR bp.awarded_on <= sqlc.narg(to_on)::date)
WHERE en.tenant_id = @tenant_id AND en.status = 'active'
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR s.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(class_id)::uuid IS NULL OR en.class_id = sqlc.narg(class_id)::uuid)
  AND (sqlc.narg(section_id)::uuid IS NULL OR en.section_id = sqlc.narg(section_id)::uuid)
GROUP BY s.id, s.full_name, s.admission_no, c.name, sec.name
ORDER BY net DESC, s.full_name
LIMIT 1000;

-- name: DcTotals :one
SELECT COALESCE(SUM(points) FILTER (WHERE points > 0), 0)::int AS merits,
       COALESCE(-SUM(points) FILTER (WHERE points < 0), 0)::int AS demerits,
       COALESCE(SUM(points), 0)::int AS net
FROM behaviour_points
WHERE tenant_id = @tenant_id AND student_id = @student_id
  AND (sqlc.narg(from_on)::date IS NULL OR awarded_on >= sqlc.narg(from_on)::date);
