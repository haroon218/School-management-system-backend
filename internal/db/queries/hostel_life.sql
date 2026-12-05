-- Hostel life (M18, 4.11b, D071).

-- name: HlMenu :many
SELECT weekday, meal, items FROM hostel_menu
WHERE tenant_id = @tenant_id AND hostel_id = @hostel_id
ORDER BY weekday, array_position(ARRAY['breakfast','lunch','snack','dinner'], meal);

-- name: HlClearMenu :exec
DELETE FROM hostel_menu WHERE tenant_id = @tenant_id AND hostel_id = @hostel_id;

-- name: HlInsertMenu :exec
INSERT INTO hostel_menu (id, tenant_id, hostel_id, weekday, meal, items)
VALUES (@id, @tenant_id, @hostel_id, @weekday, @meal, @items);

-- name: HlCurrentStay :one
-- Where the student sleeps on a day (their hostel), if anywhere.
SELECT a.hostel_id, a.branch_id, h.name AS hostel_name
FROM hostel_allocations a JOIN hostels h ON h.id = a.hostel_id
WHERE a.tenant_id = @tenant_id AND a.student_id = @student_id
  AND a.from_date <= @day::date AND COALESCE(a.to_date, 'infinity'::date) >= @day::date
ORDER BY a.from_date DESC LIMIT 1;

-- name: HlHostelBranch :one
SELECT branch_id, name FROM hostels WHERE tenant_id = @tenant_id AND id = @id;

-- name: HlInsertVisitor :exec
INSERT INTO hostel_visitors (id, tenant_id, branch_id, hostel_id, student_id, visitor_name, relation, phone, id_no, purpose,
                             in_at, logged_by)
VALUES (@id, @tenant_id, @branch_id, @hostel_id, sqlc.narg(student_id), @visitor_name, sqlc.narg(relation), sqlc.narg(phone),
        sqlc.narg(id_no), sqlc.narg(purpose), @in_at, sqlc.narg(logged_by));

-- name: HlVisitorOut :execrows
UPDATE hostel_visitors SET out_at = @out_at WHERE tenant_id = @tenant_id AND id = @id AND out_at IS NULL;

-- name: HlVisitors :many
SELECT v.id, v.branch_id, v.hostel_id, h.name AS hostel_name, v.student_id, COALESCE(s.full_name, '')::text AS student_name,
       v.visitor_name, COALESCE(v.relation, '')::text AS relation, COALESCE(v.phone, '')::text AS phone,
       COALESCE(v.id_no, '')::text AS id_no, COALESCE(v.purpose, '')::text AS purpose, v.in_at, v.out_at,
       COALESCE(u.full_name, '')::text AS logged_by_name
FROM hostel_visitors v
JOIN hostels h ON h.id = v.hostel_id
LEFT JOIN students s ON s.id = v.student_id
LEFT JOIN users u ON u.id = v.logged_by
WHERE v.tenant_id = @tenant_id
  AND (sqlc.narg(id)::uuid IS NULL OR v.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(hostel_id)::uuid IS NULL OR v.hostel_id = sqlc.narg(hostel_id)::uuid)
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR v.in_at >= sqlc.narg(from_at)::timestamptz)
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR v.in_at < sqlc.narg(to_at)::timestamptz)
  AND (NOT @inside::bool OR v.out_at IS NULL)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR v.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY v.in_at DESC
LIMIT 200;

-- name: HlOpenPass :one
-- Whether the student has a live pass (asked, approved or out) overlapping [out_at, expected_in_at].
SELECT EXISTS (SELECT 1 FROM hostel_outpasses
               WHERE tenant_id = @tenant_id AND student_id = @student_id AND status IN ('requested','approved','out')
                 AND out_at < @expected_in_at AND expected_in_at > @out_at)::bool;

-- name: HlInsertPass :exec
INSERT INTO hostel_outpasses (id, tenant_id, branch_id, hostel_id, student_id, reason, out_at, expected_in_at, escort_name,
                              status, requested_by, by_family, decided_by, decided_at)
VALUES (@id, @tenant_id, @branch_id, @hostel_id, @student_id, @reason, @out_at, @expected_in_at, sqlc.narg(escort_name),
        @status, sqlc.narg(requested_by), @by_family, sqlc.narg(decided_by), sqlc.narg(decided_at));

-- name: HlSetPass :exec
UPDATE hostel_outpasses SET status = @status,
       decided_by = COALESCE(sqlc.narg(decided_by), decided_by), decided_at = COALESCE(sqlc.narg(decided_at), decided_at),
       decision_note = COALESCE(sqlc.narg(decision_note), decision_note),
       left_at = COALESCE(sqlc.narg(left_at), left_at), returned_at = COALESCE(sqlc.narg(returned_at), returned_at)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: HlPasses :many
SELECT o.id, o.branch_id, o.hostel_id, h.name AS hostel_name, o.student_id, s.full_name AS student_name, s.admission_no,
       o.reason, o.out_at, o.expected_in_at, COALESCE(o.escort_name, '')::text AS escort_name, o.status, o.by_family,
       o.requested_by, COALESCE(ru.full_name, '')::text AS requested_by_name, COALESCE(du.full_name, '')::text AS decided_by_name,
       o.decided_at, COALESCE(o.decision_note, '')::text AS decision_note, o.left_at, o.returned_at, o.created_at
FROM hostel_outpasses o
JOIN hostels h ON h.id = o.hostel_id
JOIN students s ON s.id = o.student_id
LEFT JOIN users ru ON ru.id = o.requested_by
LEFT JOIN users du ON du.id = o.decided_by
WHERE o.tenant_id = @tenant_id
  AND (sqlc.narg(id)::uuid IS NULL OR o.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(hostel_id)::uuid IS NULL OR o.hostel_id = sqlc.narg(hostel_id)::uuid)
  AND (sqlc.narg(student_id)::uuid IS NULL OR o.student_id = sqlc.narg(student_id)::uuid)
  AND (@status::text = '' OR o.status = @status
       OR @status = 'open' AND o.status IN ('requested','approved','out'))
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR o.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY o.status = 'requested' DESC, o.out_at DESC
LIMIT 300;
