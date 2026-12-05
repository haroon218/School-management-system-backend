-- Front office (M20, 4.5, D063).

-- name: FoTenantZone :one
SELECT timezone FROM tenants WHERE id = @id;

-- name: FoBranchOK :one
SELECT EXISTS (SELECT 1 FROM branches WHERE tenant_id = @tenant_id AND id = @id)::bool;

-- name: FoEmployee :one
SELECT id, branch_id, full_name FROM employees
WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- ── Visitors ──

-- name: FoInsertVisitor :exec
INSERT INTO visitors (id, tenant_id, branch_id, name, phone, purpose, purpose_note, to_meet, employee_id, id_proof,
                      people, badge_no, in_at, notes, created_by)
VALUES (@id, @tenant_id, @branch_id, @name, sqlc.narg(phone), @purpose, sqlc.narg(purpose_note), sqlc.narg(to_meet),
        sqlc.narg(employee_id), sqlc.narg(id_proof), @people, sqlc.narg(badge_no), @in_at, sqlc.narg(notes),
        sqlc.narg(created_by));

-- name: FoUpdateVisitor :exec
UPDATE visitors SET name = @name, phone = sqlc.narg(phone), purpose = @purpose, purpose_note = sqlc.narg(purpose_note),
    to_meet = sqlc.narg(to_meet), employee_id = sqlc.narg(employee_id), id_proof = sqlc.narg(id_proof),
    people = @people, badge_no = sqlc.narg(badge_no), in_at = @in_at, notes = sqlc.narg(notes)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: FoCheckoutVisitor :exec
UPDATE visitors SET out_at = @out_at WHERE tenant_id = @tenant_id AND id = @id;

-- name: FoDeleteVisitor :exec
DELETE FROM visitors WHERE tenant_id = @tenant_id AND id = @id;

-- name: FoVisitors :many
SELECT v.id, v.branch_id, v.name, COALESCE(v.phone, '')::text AS phone, v.purpose,
       COALESCE(v.purpose_note, '')::text AS purpose_note, COALESCE(v.to_meet, '')::text AS to_meet, v.employee_id,
       COALESCE(e.full_name, '')::text AS employee_name, COALESCE(v.id_proof, '')::text AS id_proof, v.people,
       COALESCE(v.badge_no, '')::text AS badge_no, v.in_at, v.out_at, COALESCE(v.notes, '')::text AS notes
FROM visitors v
LEFT JOIN employees e ON e.id = v.employee_id
WHERE v.tenant_id = @tenant_id
  AND (sqlc.narg(id)::uuid IS NULL OR v.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR v.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR v.in_at >= sqlc.narg(from_at)::timestamptz)
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR v.in_at < sqlc.narg(to_at)::timestamptz)
  AND (NOT @inside::bool OR v.out_at IS NULL)
  AND (@q::text = '' OR v.name ILIKE '%' || @q::text || '%' OR v.phone ILIKE '%' || @q::text || '%'
       OR v.to_meet ILIKE '%' || @q::text || '%' OR e.full_name ILIKE '%' || @q::text || '%')
ORDER BY v.in_at DESC, v.id DESC
LIMIT 500;

-- ── Gate passes ──

-- name: FoStudent :one
SELECT s.id, s.branch_id, s.full_name, s.admission_no, s.status,
       COALESCE((SELECT c.name || COALESCE(' ' || sec.name, '') FROM enrollments en
                 JOIN classes c ON c.id = en.class_id
                 LEFT JOIN sections sec ON sec.id = en.section_id
                 WHERE en.tenant_id = s.tenant_id AND en.student_id = s.id AND en.status = 'active'
                 ORDER BY en.enrolled_on DESC LIMIT 1), '')::text AS class_name
FROM students s
WHERE s.tenant_id = @tenant_id AND s.id = @id AND s.deleted_at IS NULL;

-- name: FoPickups :many
-- A student's guardians, those allowed to pick up first.
SELECT g.id, g.full_name, g.phone, COALESCE(g.national_id, '')::text AS national_id, g.photo_file_id,
       sg.relationship, sg.can_pickup
FROM student_guardians sg
JOIN guardians g ON g.id = sg.guardian_id AND g.deleted_at IS NULL
WHERE sg.tenant_id = @tenant_id AND sg.student_id = @student_id
ORDER BY sg.can_pickup DESC, sg.is_primary_contact DESC, g.full_name;

-- name: FoInsertGatePass :exec
INSERT INTO gate_passes (id, tenant_id, branch_id, pass_no, student_id, guardian_id, picked_by_name, picked_by_relation,
                         picked_by_phone, picked_by_id_no, authorised, override_reason, reason, out_at, issued_by)
VALUES (@id, @tenant_id, @branch_id, @pass_no, @student_id, sqlc.narg(guardian_id), @picked_by_name, @picked_by_relation,
        sqlc.narg(picked_by_phone), sqlc.narg(picked_by_id_no), @authorised, sqlc.narg(override_reason), @reason, @out_at,
        sqlc.narg(issued_by));

-- name: FoReturnGatePass :exec
UPDATE gate_passes SET returned_at = @returned_at WHERE tenant_id = @tenant_id AND id = @id;

-- name: FoGatePasses :many
SELECT p.id, p.branch_id, p.pass_no, p.student_id, s.full_name AS student_name, s.admission_no,
       COALESCE((SELECT c.name || COALESCE(' ' || sec.name, '') FROM enrollments en
                 JOIN classes c ON c.id = en.class_id
                 LEFT JOIN sections sec ON sec.id = en.section_id
                 WHERE en.tenant_id = p.tenant_id AND en.student_id = p.student_id AND en.status = 'active'
                 ORDER BY en.enrolled_on DESC LIMIT 1), '')::text AS class_name,
       p.guardian_id, p.picked_by_name, p.picked_by_relation, COALESCE(p.picked_by_phone, '')::text AS picked_by_phone,
       COALESCE(p.picked_by_id_no, '')::text AS picked_by_id_no, p.authorised,
       COALESCE(p.override_reason, '')::text AS override_reason, p.reason, p.out_at, p.returned_at,
       COALESCE(u.full_name, '')::text AS issued_by_name
FROM gate_passes p
JOIN students s ON s.id = p.student_id
LEFT JOIN users u ON u.id = p.issued_by
WHERE p.tenant_id = @tenant_id
  AND (sqlc.narg(id)::uuid IS NULL OR p.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(student_id)::uuid IS NULL OR p.student_id = sqlc.narg(student_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR p.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR p.out_at >= sqlc.narg(from_at)::timestamptz)
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR p.out_at < sqlc.narg(to_at)::timestamptz)
  AND (@q::text = '' OR s.full_name ILIKE '%' || @q::text || '%' OR s.admission_no ILIKE '%' || @q::text || '%'
       OR p.picked_by_name ILIKE '%' || @q::text || '%' OR p.pass_no ILIKE '%' || @q::text || '%')
ORDER BY p.out_at DESC, p.id DESC
LIMIT 500;

-- ── Post ──

-- name: FoInsertPostal :exec
INSERT INTO postal_logs (id, tenant_id, branch_id, direction, date, party, address, kind, courier, reference_no,
                         subject, internal_party, notes, created_by)
VALUES (@id, @tenant_id, @branch_id, @direction, @date, @party, sqlc.narg(address), @kind, sqlc.narg(courier),
        sqlc.narg(reference_no), sqlc.narg(subject), sqlc.narg(internal_party), sqlc.narg(notes), sqlc.narg(created_by));

-- name: FoUpdatePostal :exec
UPDATE postal_logs SET date = @date, party = @party, address = sqlc.narg(address), kind = @kind,
    courier = sqlc.narg(courier), reference_no = sqlc.narg(reference_no), subject = sqlc.narg(subject),
    internal_party = sqlc.narg(internal_party), notes = sqlc.narg(notes)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: FoHandoverPostal :exec
UPDATE postal_logs SET handed_over_at = @handed_over_at, handed_over_to = @handed_over_to
WHERE tenant_id = @tenant_id AND id = @id;

-- name: FoDeletePostal :exec
DELETE FROM postal_logs WHERE tenant_id = @tenant_id AND id = @id;

-- name: FoPostal :many
SELECT id, branch_id, direction, date, party, COALESCE(address, '')::text AS address, kind,
       COALESCE(courier, '')::text AS courier, COALESCE(reference_no, '')::text AS reference_no,
       COALESCE(subject, '')::text AS subject, COALESCE(internal_party, '')::text AS internal_party,
       handed_over_at, COALESCE(handed_over_to, '')::text AS handed_over_to, COALESCE(notes, '')::text AS notes
FROM postal_logs
WHERE tenant_id = @tenant_id
  AND (sqlc.narg(id)::uuid IS NULL OR id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(from_date)::date IS NULL OR date >= sqlc.narg(from_date)::date)
  AND (sqlc.narg(to_date)::date IS NULL OR date <= sqlc.narg(to_date)::date)
  AND (@direction::text = '' OR direction = @direction::text)
  AND (NOT @pending::bool OR (direction = 'in' AND handed_over_at IS NULL))
  AND (@q::text = '' OR party ILIKE '%' || @q::text || '%' OR subject ILIKE '%' || @q::text || '%'
       OR reference_no ILIKE '%' || @q::text || '%' OR internal_party ILIKE '%' || @q::text || '%')
ORDER BY date DESC, created_at DESC
LIMIT 500;

-- ── Calls ──

-- name: FoInsertCall :exec
INSERT INTO call_logs (id, tenant_id, branch_id, direction, called_at, name, phone, purpose, notes, duration_minutes,
                       follow_up_on, created_by)
VALUES (@id, @tenant_id, @branch_id, @direction, @called_at, @name, sqlc.narg(phone), @purpose, sqlc.narg(notes),
        sqlc.narg(duration_minutes), sqlc.narg(follow_up_on), sqlc.narg(created_by));

-- name: FoUpdateCall :exec
UPDATE call_logs SET direction = @direction, called_at = @called_at, name = @name, phone = sqlc.narg(phone),
    purpose = @purpose, notes = sqlc.narg(notes), duration_minutes = sqlc.narg(duration_minutes),
    follow_up_on = sqlc.narg(follow_up_on)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: FoFollowedUp :exec
UPDATE call_logs SET followed_up_at = sqlc.narg(followed_up_at) WHERE tenant_id = @tenant_id AND id = @id;

-- name: FoDeleteCall :exec
DELETE FROM call_logs WHERE tenant_id = @tenant_id AND id = @id;

-- name: FoCalls :many
SELECT id, branch_id, direction, called_at, name, COALESCE(phone, '')::text AS phone, purpose,
       COALESCE(notes, '')::text AS notes, duration_minutes, follow_up_on, followed_up_at
FROM call_logs
WHERE tenant_id = @tenant_id
  AND (sqlc.narg(id)::uuid IS NULL OR id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR called_at >= sqlc.narg(from_at)::timestamptz)
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR called_at < sqlc.narg(to_at)::timestamptz)
  AND (sqlc.narg(due_by)::date IS NULL OR (follow_up_on <= sqlc.narg(due_by)::date AND followed_up_at IS NULL))
  AND (@purpose::text = '' OR purpose = @purpose::text)
  AND (@q::text = '' OR name ILIKE '%' || @q::text || '%' OR phone ILIKE '%' || @q::text || '%'
       OR notes ILIKE '%' || @q::text || '%')
ORDER BY called_at DESC, id DESC
LIMIT 500;

-- ── Summary ──

-- name: FoSummary :one
SELECT
  (SELECT count(*) FROM visitors v WHERE v.tenant_id = @tenant_id
     AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR v.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
     AND v.in_at >= @from_at AND v.in_at < @to_at)::int AS visitors_today,
  (SELECT count(*) FROM visitors v WHERE v.tenant_id = @tenant_id
     AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR v.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
     AND v.out_at IS NULL)::int AS inside_now,
  (SELECT count(*) FROM gate_passes p WHERE p.tenant_id = @tenant_id
     AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR p.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
     AND p.out_at >= @from_at AND p.out_at < @to_at)::int AS gate_passes_today,
  (SELECT count(*) FROM postal_logs l WHERE l.tenant_id = @tenant_id
     AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR l.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
     AND l.direction = 'in' AND l.handed_over_at IS NULL)::int AS post_pending,
  (SELECT count(*) FROM postal_logs l WHERE l.tenant_id = @tenant_id
     AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR l.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
     AND l.date = @day::date)::int AS post_today,
  (SELECT count(*) FROM call_logs c WHERE c.tenant_id = @tenant_id
     AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR c.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
     AND c.called_at >= @from_at AND c.called_at < @to_at)::int AS calls_today,
  (SELECT count(*) FROM call_logs c WHERE c.tenant_id = @tenant_id
     AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR c.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
     AND c.follow_up_on <= @day::date AND c.followed_up_at IS NULL)::int AS follow_ups_due;
