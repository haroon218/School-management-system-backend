-- name: ReportsTenantTimezone :one
SELECT timezone, currency FROM tenants WHERE id = @tenant_id;

-- name: ReportsStudentsByStatus :many
SELECT status, count(*)::int AS students FROM students
WHERE tenant_id = @tenant_id AND deleted_at IS NULL
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
GROUP BY status ORDER BY status;

-- name: ReportsNewAdmissions :one
SELECT count(*)::int FROM students
WHERE tenant_id = @tenant_id AND deleted_at IS NULL AND admission_date >= @from_date AND admission_date < @to_date
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]));

-- name: ReportsEnrolmentTrend :many
-- Students enrolled per academic year (latest 5 years, oldest first).
SELECT y.id, y.name, y.start_date, y.status,
       (SELECT count(*) FROM enrollments en WHERE en.academic_year_id = y.id AND en.status <> 'transferred')::int AS students
FROM academic_years y
WHERE y.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR y.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY y.start_date DESC
LIMIT 5;

-- name: ReportsStaff :many
SELECT status, count(*)::int AS employees FROM employees
WHERE tenant_id = @tenant_id AND deleted_at IS NULL AND status IN ('active','on_leave')
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
GROUP BY status;

-- name: ReportsBilled :one
SELECT COALESCE(sum(net_minor), 0)::bigint AS net_minor, count(*)::int AS invoices FROM invoices
WHERE tenant_id = @tenant_id AND status <> 'void' AND issue_date >= @from_date AND issue_date < @to_date
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]));

-- name: ReportsCollectedByMode :many
SELECT mode, COALESCE(sum(amount_minor), 0)::bigint AS amount_minor, count(*)::int AS payments FROM payments
WHERE tenant_id = @tenant_id AND status = 'completed' AND paid_at >= @from_ts AND paid_at < @to_ts
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
GROUP BY mode ORDER BY 2 DESC;

-- name: ReportsAgeing :one
-- Unpaid balances by days past due on the given day.
SELECT COALESCE(sum(balance_minor), 0)::bigint AS outstanding_minor,
       COALESCE(sum(balance_minor) FILTER (WHERE late <= 0), 0)::bigint AS current_minor,
       COALESCE(sum(balance_minor) FILTER (WHERE late BETWEEN 1 AND 30), 0)::bigint AS d1_30_minor,
       COALESCE(sum(balance_minor) FILTER (WHERE late BETWEEN 31 AND 60), 0)::bigint AS d31_60_minor,
       COALESCE(sum(balance_minor) FILTER (WHERE late BETWEEN 61 AND 90), 0)::bigint AS d61_90_minor,
       COALESCE(sum(balance_minor) FILTER (WHERE late > 90), 0)::bigint AS d90_plus_minor
FROM (
    SELECT balance_minor, (sqlc.arg(today)::date - due_date) AS late
    FROM invoices
    WHERE tenant_id = @tenant_id AND status IN ('issued','partially_paid','overdue') AND balance_minor > 0
      AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
) a;

-- name: ReportsDefaulters :many
-- Students with overdue balances, largest first.
SELECT s.id, s.full_name, s.admission_no, s.branch_id, sum(i.balance_minor)::bigint AS overdue_minor,
       min(i.due_date)::date AS oldest_due_date, count(*)::int AS invoices
FROM invoices i JOIN students s ON s.id = i.student_id
WHERE i.tenant_id = @tenant_id AND i.status IN ('issued','partially_paid','overdue') AND i.balance_minor > 0
  AND i.due_date < @today::date
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR i.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
GROUP BY s.id, s.full_name, s.admission_no, s.branch_id
ORDER BY overdue_minor DESC, oldest_due_date, s.id
LIMIT @lim;

-- name: ReportsRecentPayments :many
SELECT p.id, p.student_id, s.full_name AS student_name, p.receipt_no, p.amount_minor, p.mode, p.paid_at, p.status
FROM payments p JOIN students s ON s.id = p.student_id
WHERE p.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR p.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY p.paid_at DESC, p.id DESC
LIMIT @lim;

-- name: ReportsUpcomingEvents :many
SELECT id, branch_id, type, title, start_date, end_date FROM calendar_events
WHERE tenant_id = @tenant_id AND end_date >= @from_date AND start_date < @to_date
  AND (branch_id IS NULL OR sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY start_date, id
LIMIT @lim;

-- name: ReportsAttendanceDay :one
-- Student attendance marked on a date (one register per section: daily, else the first period).
SELECT count(*)::int AS marked,
       count(*) FILTER (WHERE r.status IN ('present','late'))::int AS present,
       count(*) FILTER (WHERE r.status = 'half_day')::int AS half_day,
       count(*) FILTER (WHERE r.status = 'excused')::int AS excused,
       count(DISTINCT s.section_id)::int AS sections_marked
FROM attendance_day_sessions s JOIN attendance_records r ON r.session_id = s.id
WHERE s.tenant_id = @tenant_id AND s.date = @date
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR s.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]));
