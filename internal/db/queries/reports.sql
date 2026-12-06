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

-- ── Teacher dashboard (5.3) ──────────────────────────────────────────────

-- name: ReportsTeacherEmployee :one
SELECT id, full_name, branch_id FROM employees
WHERE tenant_id = @tenant_id AND user_id = @user_id AND deleted_at IS NULL;

-- name: ReportsSchoolOpen :one
-- Whether a branch teaches on a date: not a weekly off and no holiday or vacation covering it.
SELECT (NOT EXISTS (SELECT 1 FROM weekly_offs wo WHERE wo.tenant_id = @tenant_id::uuid AND wo.branch_id = @branch_id::uuid
                    AND wo.weekday = @weekday::smallint)
        AND NOT EXISTS (SELECT 1 FROM calendar_events ce
                        WHERE ce.tenant_id = @tenant_id::uuid AND (ce.branch_id IS NULL OR ce.branch_id = @branch_id::uuid)
                          AND NOT ce.is_working_day AND @date::date BETWEEN ce.start_date AND ce.end_date))::bool AS open;

-- name: ReportsTeacherLessons :many
-- A teacher's lessons on a date from the timetables in effect: their own (with who covers any given away)
-- and the ones they cover for others; register_taken is the lesson's period register.
WITH cur AS (
    SELECT DISTINCT ON (section_id) id FROM timetables
    WHERE tenant_id = @tenant_id AND status IN ('published', 'archived') AND effective_from <= @date::date
    ORDER BY section_id, version DESC
), subs AS (
    SELECT timetable_slot_id, substitute_employee_id FROM substitutions WHERE tenant_id = @tenant_id AND date = @date::date
)
SELECT sl.id, p.name AS period_name, sl.period_id,
       to_char(p.start_time, 'HH24:MI')::text AS start_time, to_char(p.end_time, 'HH24:MI')::text AS end_time,
       t.section_id, sec.name AS section_name, c.name AS class_name,
       COALESCE(sub.name, '')::text AS subject_name, sub.color AS subject_color, COALESCE(r.name, '')::text AS room_name,
       COALESCE(su.substitute_employee_id = @employee_id::uuid, false)::bool AS covering,
       COALESCE(CASE WHEN su.substitute_employee_id <> @employee_id::uuid THEN se.full_name END, '')::text AS covered_by,
       EXISTS (SELECT 1 FROM attendance_sessions a WHERE a.section_id = t.section_id AND a.date = @date::date
               AND a.period_id = sl.period_id)::bool AS register_taken
FROM timetable_slots sl
JOIN cur ON cur.id = sl.timetable_id
JOIN periods p ON p.id = sl.period_id
JOIN timetables t ON t.id = sl.timetable_id
JOIN sections sec ON sec.id = t.section_id
JOIN classes c ON c.id = sec.class_id
LEFT JOIN subjects sub ON sub.id = sl.subject_id
LEFT JOIN rooms r ON r.id = sl.room_id
LEFT JOIN subs su ON su.timetable_slot_id = sl.id
LEFT JOIN employees se ON se.id = su.substitute_employee_id
WHERE sl.tenant_id = @tenant_id AND sl.weekday = @weekday::smallint
  AND (sl.employee_id = @employee_id::uuid OR su.substitute_employee_id = @employee_id::uuid)
ORDER BY p.start_time, c.name, sec.name;

-- name: ReportsTeacherRegisters :many
-- Sections the teacher is class teacher of (active years) and whether today's register is taken.
SELECT sec.id AS section_id, sec.name AS section_name, c.name AS class_name,
       (SELECT count(*) FROM enrollments en WHERE en.section_id = sec.id AND en.status = 'active')::int AS students,
       (ds.id IS NOT NULL)::bool AS taken,
       COALESCE((SELECT count(*) FROM attendance_records ar WHERE ar.session_id = ds.id AND ar.status = 'absent'), 0)::int AS absent
FROM sections sec
JOIN classes c ON c.id = sec.class_id
JOIN academic_years ay ON ay.id = sec.academic_year_id AND ay.status = 'active'
LEFT JOIN attendance_day_sessions ds ON ds.section_id = sec.id AND ds.date = @date::date
WHERE sec.tenant_id = @tenant_id AND sec.class_teacher_id = @employee_id::uuid
ORDER BY c.sort, c.name, sec.name;

-- name: ReportsTeacherMarks :many
-- Mark sheets still to fill or resubmit for papers of open exams in sections the teacher teaches that subject.
SELECT x.id AS exam_id, x.name AS exam_name, p.id AS paper_id, p.date AS paper_date, s.id AS section_id,
       s.name AS section_name, c.name AS class_name, sj.name AS subject_name, ms.returned_reason,
       (SELECT count(*) FROM enrollments en
        LEFT JOIN class_subjects cs ON cs.class_id = p.class_id AND cs.academic_year_id = en.academic_year_id AND cs.subject_id = p.subject_id
        WHERE en.section_id = s.id AND en.academic_year_id = x.academic_year_id AND en.status NOT IN ('transferred', 'left')
          AND (cs.id IS NULL OR (NOT cs.is_optional AND cs.elective_group_id IS NULL)
               OR EXISTS (SELECT 1 FROM student_electives se WHERE se.enrollment_id = en.id AND se.class_subject_id = cs.id)))::int AS students,
       (SELECT count(*) FROM marks m JOIN enrollments en ON en.id = m.enrollment_id
        WHERE m.exam_paper_id = p.id AND en.section_id = s.id)::int AS entered
FROM exam_papers p
JOIN exams x ON x.id = p.exam_id AND x.status IN ('ongoing', 'marks_entry')
JOIN classes c ON c.id = p.class_id
JOIN subjects sj ON sj.id = p.subject_id
JOIN sections s ON s.class_id = p.class_id AND s.academic_year_id = x.academic_year_id
JOIN teacher_assignments ta ON ta.section_id = s.id AND ta.subject_id = p.subject_id AND ta.employee_id = @employee_id::uuid
LEFT JOIN mark_sheets ms ON ms.exam_paper_id = p.id AND ms.section_id = s.id
WHERE p.tenant_id = @tenant_id AND COALESCE(ms.status, 'draft') = 'draft'
  AND (p.date IS NULL OR p.date <= @date::date)
ORDER BY p.date NULLS LAST, x.name, c.sort, c.name, s.name, sj.name
LIMIT @lim;

-- name: ReportsTeacherHomework :many
-- The teacher's published homework with hand-ins waiting to be marked, oldest due first.
SELECT h.id, h.title, h.due_at, sec.name AS section_name, c.name AS class_name, sj.name AS subject_name,
       count(hs.id)::int AS waiting
FROM homework h
JOIN homework_submissions hs ON hs.homework_id = h.id AND hs.status IN ('submitted', 'late')
JOIN sections sec ON sec.id = h.section_id
JOIN classes c ON c.id = sec.class_id
JOIN subjects sj ON sj.id = h.subject_id
WHERE h.tenant_id = @tenant_id AND h.created_by = @user_id AND h.status = 'published'
GROUP BY h.id, sec.name, c.name, sj.name
ORDER BY h.due_at, h.id
LIMIT @lim;
