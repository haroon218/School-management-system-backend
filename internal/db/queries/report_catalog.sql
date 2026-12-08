-- Report catalog (D092). Every query is read-only and tenant-scoped; branch_ids NULL means every branch the
-- caller may see (the service resolves it). Money is minor units, percentages are rounded to one decimal.

-- ── Parameter checks and options ──────────────────────────────────────────────

-- name: RcYear :one
SELECT id, branch_id, name, start_date, end_date FROM academic_years WHERE tenant_id = @tenant_id AND id = @id;

-- name: RcBranches :many
SELECT id FROM branches WHERE tenant_id = @tenant_id AND deleted_at IS NULL ORDER BY is_main DESC, name;

-- name: RcBranchCurrentYear :one
-- The branch's year covering today, else its latest.
SELECT id FROM academic_years
WHERE tenant_id = @tenant_id AND branch_id = @branch_id
ORDER BY (sqlc.arg(today)::date BETWEEN start_date AND end_date) DESC, start_date DESC
LIMIT 1;

-- name: RcOptClasses :many
SELECT c.id, c.name, ''::text AS parent FROM classes c
WHERE c.tenant_id = @tenant_id AND c.branch_id = @branch_id AND c.deleted_at IS NULL
ORDER BY c.sort, c.name;

-- name: RcOptSections :many
SELECT s.id, (c.name || ' ' || s.name)::text AS name, s.class_id::text AS parent
FROM sections s JOIN classes c ON c.id = s.class_id
WHERE s.tenant_id = @tenant_id AND s.academic_year_id = @academic_year_id
ORDER BY c.sort, c.name, s.name;

-- name: RcOptExams :many
SELECT id, name, ''::text AS parent FROM exams
WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id
ORDER BY start_date DESC NULLS LAST, name;

-- name: RcOptDepartments :many
SELECT id, name, ''::text AS parent FROM departments
WHERE tenant_id = @tenant_id AND deleted_at IS NULL ORDER BY name;

-- name: RcOptRoutes :many
SELECT id, name, ''::text AS parent FROM transport_routes
WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id ORDER BY name;

-- name: RcOptStores :many
SELECT id, name, ''::text AS parent FROM inventory_stores
WHERE tenant_id = @tenant_id AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY name;

-- name: RcOptLeaveTypes :many
SELECT id, name, ''::text AS parent FROM leave_types WHERE tenant_id = @tenant_id ORDER BY sort, name;

-- name: RcClassInYear :one
SELECT EXISTS (SELECT 1 FROM classes c JOIN academic_years y ON y.branch_id = c.branch_id
               WHERE c.tenant_id = sqlc.arg(tenant_id)::uuid AND c.id = sqlc.arg(id)::uuid AND y.id = sqlc.arg(academic_year_id)::uuid);

-- name: RcSectionInYear :one
-- The section belongs to the year (and to the class, when one is chosen).
SELECT EXISTS (SELECT 1 FROM sections x WHERE x.tenant_id = sqlc.arg(tenant_id)::uuid AND x.id = sqlc.arg(id)::uuid
               AND x.academic_year_id = sqlc.arg(academic_year_id)::uuid
               AND (sqlc.narg(class_id)::uuid IS NULL OR x.class_id = sqlc.narg(class_id)::uuid));

-- name: RcExamInYear :one
SELECT EXISTS (SELECT 1 FROM exams x WHERE x.tenant_id = sqlc.arg(tenant_id)::uuid AND x.id = sqlc.arg(id)::uuid
               AND x.academic_year_id = sqlc.arg(academic_year_id)::uuid);

-- name: RcRouteInYear :one
SELECT EXISTS (SELECT 1 FROM transport_routes x WHERE x.tenant_id = sqlc.arg(tenant_id)::uuid AND x.id = sqlc.arg(id)::uuid
               AND x.academic_year_id = sqlc.arg(academic_year_id)::uuid);

-- name: RcDepartmentExists :one
SELECT EXISTS (SELECT 1 FROM departments x WHERE x.tenant_id = sqlc.arg(tenant_id)::uuid AND x.id = sqlc.arg(id)::uuid AND x.deleted_at IS NULL);

-- name: RcStoreExists :one
SELECT EXISTS (SELECT 1 FROM inventory_stores x WHERE x.tenant_id = sqlc.arg(tenant_id)::uuid AND x.id = sqlc.arg(id)::uuid);

-- name: RcLeaveTypeExists :one
SELECT EXISTS (SELECT 1 FROM leave_types x WHERE x.tenant_id = sqlc.arg(tenant_id)::uuid AND x.id = sqlc.arg(id)::uuid);

-- ── Saved views ───────────────────────────────────────────────────────────────

-- name: RcListViews :many
SELECT v.id, v.report_id, v.name, v.params, v.shared, v.user_id, u.full_name AS owner_name, v.created_at
FROM report_views v JOIN users u ON u.id = v.user_id
WHERE v.tenant_id = @tenant_id AND v.report_id = @report_id AND (v.user_id = @user_id OR v.shared)
ORDER BY v.name, v.id;

-- name: RcCreateView :one
INSERT INTO report_views (id, tenant_id, user_id, report_id, name, params, shared)
VALUES (@id, @tenant_id, @user_id, @report_id, @name, @params, @shared)
RETURNING id, report_id, name, params, shared, user_id, created_at;

-- name: RcViewOwner :one
SELECT user_id FROM report_views WHERE tenant_id = @tenant_id AND id = @id;

-- name: RcDeleteView :exec
DELETE FROM report_views WHERE tenant_id = @tenant_id AND id = @id;

-- name: RcCountViews :one
SELECT count(*)::int FROM report_views WHERE tenant_id = @tenant_id AND user_id = @user_id;

-- ── Students ──────────────────────────────────────────────────────────────────

-- name: RcStudentRegister :many
SELECT s.admission_no, s.full_name AS student, c.name AS class, sec.name AS section, COALESCE(e.roll_no, '') AS roll_no,
       s.gender, s.dob, COALESCE(g.full_name, '') AS guardian, COALESCE(g.phone, '') AS phone,
       s.admission_date AS admitted_on, e.status, s.custom_fields
FROM enrollments e
JOIN students s ON s.id = e.student_id AND s.deleted_at IS NULL
JOIN classes c ON c.id = e.class_id
JOIN sections sec ON sec.id = e.section_id
LEFT JOIN LATERAL (
    SELECT gu.full_name, gu.phone FROM student_guardians sg JOIN guardians gu ON gu.id = sg.guardian_id
    WHERE sg.student_id = s.id ORDER BY sg.is_primary_contact DESC, sg.created_at LIMIT 1
) g ON true
WHERE e.tenant_id = @tenant_id AND e.academic_year_id = @academic_year_id
  AND (sqlc.narg(class_id)::uuid IS NULL OR e.class_id = sqlc.narg(class_id)::uuid)
  AND (sqlc.narg(section_id)::uuid IS NULL OR e.section_id = sqlc.narg(section_id)::uuid)
  AND (sqlc.narg(status)::text IS NULL OR e.status = sqlc.narg(status)::text)
  AND (sqlc.narg(gender)::text IS NULL OR s.gender = sqlc.narg(gender)::text)
ORDER BY c.sort, c.name, sec.name, NULLIF(regexp_replace(COALESCE(e.roll_no, ''), '\D', '', 'g'), '')::int NULLS LAST, s.full_name
LIMIT @lim;

-- name: RcClassStrength :many
SELECT c.name AS class,
       (SELECT count(*) FROM sections x WHERE x.class_id = c.id AND x.academic_year_id = @academic_year_id)::int AS sections,
       count(e.id) FILTER (WHERE s.gender = 'male')::int AS boys,
       count(e.id) FILTER (WHERE s.gender = 'female')::int AS girls,
       count(e.id) FILTER (WHERE s.gender IS NULL OR s.gender NOT IN ('male', 'female'))::int AS other,
       count(e.id)::int AS total,
       (SELECT COALESCE(sum(x.capacity), 0) FROM sections x WHERE x.class_id = c.id AND x.academic_year_id = @academic_year_id)::int AS capacity
FROM classes c
JOIN academic_years y ON y.id = @academic_year_id AND y.branch_id = c.branch_id
LEFT JOIN enrollments e ON e.class_id = c.id AND e.academic_year_id = @academic_year_id AND e.status = 'active'
LEFT JOIN students s ON s.id = e.student_id
WHERE c.tenant_id = @tenant_id AND c.deleted_at IS NULL
GROUP BY c.id, c.name, c.sort
ORDER BY c.sort, c.name;

-- name: RcNewAdmissions :many
SELECT s.admission_date AS admitted_on, s.admission_no, s.full_name AS student, c.name AS class, sec.name AS section,
       s.gender, COALESCE(g.full_name, '') AS guardian, COALESCE(g.phone, '') AS phone
FROM enrollments e
JOIN students s ON s.id = e.student_id AND s.deleted_at IS NULL
JOIN classes c ON c.id = e.class_id
JOIN sections sec ON sec.id = e.section_id
LEFT JOIN LATERAL (
    SELECT gu.full_name, gu.phone FROM student_guardians sg JOIN guardians gu ON gu.id = sg.guardian_id
    WHERE sg.student_id = s.id ORDER BY sg.is_primary_contact DESC, sg.created_at LIMIT 1
) g ON true
WHERE e.tenant_id = @tenant_id AND e.academic_year_id = @academic_year_id
  AND s.admission_date BETWEEN @from_date::date AND @to_date::date
  AND (sqlc.narg(class_id)::uuid IS NULL OR e.class_id = sqlc.narg(class_id)::uuid)
ORDER BY s.admission_date, s.admission_no
LIMIT @lim;

-- ── Attendance ────────────────────────────────────────────────────────────────

-- name: RcStudentAttendance :many
-- Day registers only (attendance_day_sessions). Present and late count a day, a half day counts half; leave and
-- excused days are left out of the percentage.
SELECT s.admission_no, s.full_name AS student, c.name AS class, sec.name AS section,
       count(r.id)::int AS days,
       count(r.id) FILTER (WHERE r.status = 'present')::int AS present,
       count(r.id) FILTER (WHERE r.status = 'absent')::int AS absent,
       count(r.id) FILTER (WHERE r.status = 'late')::int AS late,
       count(r.id) FILTER (WHERE r.status = 'half_day')::int AS half_day,
       count(r.id) FILTER (WHERE r.status IN ('leave', 'excused'))::int AS leave,
       COALESCE(round(100.0 * sum(CASE WHEN r.status IN ('present', 'late') THEN 1 WHEN r.status = 'half_day' THEN 0.5 ELSE 0 END)
             / NULLIF(count(r.id) FILTER (WHERE r.status NOT IN ('leave', 'excused')), 0), 1), 0)::float8 AS percent
FROM enrollments e
JOIN students s ON s.id = e.student_id AND s.deleted_at IS NULL
JOIN classes c ON c.id = e.class_id
JOIN sections sec ON sec.id = e.section_id
LEFT JOIN attendance_day_sessions ds ON ds.section_id = e.section_id AND ds.date BETWEEN @from_date::date AND @to_date::date
LEFT JOIN attendance_records r ON r.session_id = ds.id AND r.student_id = e.student_id
WHERE e.tenant_id = @tenant_id AND e.academic_year_id = @academic_year_id AND e.status = 'active'
  AND (sqlc.narg(class_id)::uuid IS NULL OR e.class_id = sqlc.narg(class_id)::uuid)
  AND (sqlc.narg(section_id)::uuid IS NULL OR e.section_id = sqlc.narg(section_id)::uuid)
GROUP BY s.id, s.admission_no, s.full_name, c.name, c.sort, sec.name
ORDER BY c.sort, c.name, sec.name, s.full_name
LIMIT @lim;

-- name: RcDailyAttendance :many
SELECT c.name AS class, sec.name AS section,
       (SELECT count(*) FROM enrollments x WHERE x.section_id = sec.id AND x.status = 'active')::int AS strength,
       (ds.id IS NOT NULL) AS marked,
       count(r.id) FILTER (WHERE r.status = 'present')::int AS present,
       count(r.id) FILTER (WHERE r.status = 'absent')::int AS absent,
       count(r.id) FILTER (WHERE r.status = 'late')::int AS late,
       count(r.id) FILTER (WHERE r.status NOT IN ('present', 'absent', 'late'))::int AS other,
       COALESCE(round(100.0 * count(r.id) FILTER (WHERE r.status IN ('present', 'late'))
             / NULLIF(count(r.id) FILTER (WHERE r.status NOT IN ('leave', 'excused')), 0), 1), 0)::float8 AS percent
FROM sections sec
JOIN classes c ON c.id = sec.class_id
LEFT JOIN attendance_day_sessions ds ON ds.section_id = sec.id AND ds.date = @on_date::date
LEFT JOIN attendance_records r ON r.session_id = ds.id
WHERE sec.tenant_id = @tenant_id AND sec.academic_year_id = @academic_year_id
  AND (sqlc.narg(class_id)::uuid IS NULL OR sec.class_id = sqlc.narg(class_id)::uuid)
GROUP BY c.name, c.sort, sec.id, sec.name, ds.id
ORDER BY c.sort, c.name, sec.name;

-- name: RcStaffAttendance :many
SELECT e.employee_code AS code, e.full_name AS staff, COALESCE(d.name, '') AS department, COALESCE(g.name, '') AS designation,
       count(a.id)::int AS days,
       count(a.id) FILTER (WHERE a.status = 'present')::int AS present,
       count(a.id) FILTER (WHERE a.status = 'late')::int AS late,
       count(a.id) FILTER (WHERE a.status = 'half_day')::int AS half_day,
       count(a.id) FILTER (WHERE a.status = 'absent')::int AS absent,
       count(a.id) FILTER (WHERE a.status = 'leave')::int AS leave,
       COALESCE(round(100.0 * sum(CASE WHEN a.status IN ('present', 'late') THEN 1 WHEN a.status = 'half_day' THEN 0.5 ELSE 0 END)
             / NULLIF(count(a.id) FILTER (WHERE a.status <> 'leave'), 0), 1), 0)::float8 AS percent
FROM employees e
LEFT JOIN departments d ON d.id = e.department_id
LEFT JOIN designations g ON g.id = e.designation_id
LEFT JOIN staff_attendance a ON a.employee_id = e.id AND a.date BETWEEN @from_date::date AND @to_date::date
WHERE e.tenant_id = @tenant_id AND e.deleted_at IS NULL AND e.status IN ('active', 'on_leave')
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(department_id)::uuid IS NULL OR e.department_id = sqlc.narg(department_id)::uuid)
GROUP BY e.id, e.employee_code, e.full_name, d.name, g.name
ORDER BY e.full_name
LIMIT @lim;

-- ── Fees ──────────────────────────────────────────────────────────────────────

-- name: RcCollections :many
SELECT p.paid_at, p.receipt_no, s.full_name AS student, s.admission_no, COALESCE(cls.name, '') AS class,
       p.mode, COALESCE(p.reference, '') AS reference, p.amount_minor AS amount
FROM payments p
JOIN students s ON s.id = p.student_id
LEFT JOIN LATERAL (
    SELECT c.name FROM enrollments e JOIN classes c ON c.id = e.class_id
    WHERE e.student_id = s.id ORDER BY e.enrolled_on DESC NULLS LAST, e.created_at DESC LIMIT 1
) cls ON true
WHERE p.tenant_id = @tenant_id AND p.status = 'completed'
  AND p.paid_at >= @from_ts AND p.paid_at < @to_ts
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR p.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(mode)::text IS NULL OR p.mode = sqlc.narg(mode)::text)
ORDER BY p.paid_at, p.receipt_no
LIMIT @lim;

-- name: RcDailyCollection :many
SELECT (p.paid_at AT TIME ZONE @tz::text)::date AS day,
       count(*)::int AS payments,
       COALESCE(sum(p.amount_minor) FILTER (WHERE p.mode = 'cash'), 0)::bigint AS cash,
       COALESCE(sum(p.amount_minor) FILTER (WHERE p.mode IN ('bank_deposit', 'bank_transfer')), 0)::bigint AS bank,
       COALESCE(sum(p.amount_minor) FILTER (WHERE p.mode = 'cheque'), 0)::bigint AS cheque,
       COALESCE(sum(p.amount_minor) FILTER (WHERE p.mode NOT IN ('cash', 'bank_deposit', 'bank_transfer', 'cheque')), 0)::bigint AS other,
       sum(p.amount_minor)::bigint AS total
FROM payments p
WHERE p.tenant_id = @tenant_id AND p.status = 'completed'
  AND p.paid_at >= @from_ts AND p.paid_at < @to_ts
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR p.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
GROUP BY 1
ORDER BY 1;

-- name: RcOutstanding :many
SELECT s.admission_no, s.full_name AS student, c.name AS class, sec.name AS section,
       COALESCE(g.full_name, '') AS guardian, COALESCE(g.phone, '') AS phone,
       count(i.id)::int AS invoices,
       sum(i.net_minor + i.fine_minor)::bigint AS billed,
       sum(i.paid_minor)::bigint AS paid,
       sum(i.balance_minor)::bigint AS balance,
       COALESCE(sum(i.balance_minor) FILTER (WHERE i.due_date < @as_of::date), 0)::bigint AS overdue,
       min(i.due_date) FILTER (WHERE i.balance_minor > 0)::date AS oldest_due,
       GREATEST(0, sqlc.arg(as_of)::date - min(i.due_date) FILTER (WHERE i.balance_minor > 0))::int AS days_overdue
FROM invoices i
JOIN enrollments e ON e.id = i.enrollment_id
JOIN students s ON s.id = i.student_id
JOIN classes c ON c.id = e.class_id
JOIN sections sec ON sec.id = e.section_id
LEFT JOIN LATERAL (
    SELECT gu.full_name, gu.phone FROM student_guardians sg JOIN guardians gu ON gu.id = sg.guardian_id
    WHERE sg.student_id = s.id ORDER BY sg.is_fee_payer DESC, sg.is_primary_contact DESC, sg.created_at LIMIT 1
) g ON true
WHERE i.tenant_id = @tenant_id AND i.academic_year_id = @academic_year_id
  AND i.status IN ('issued', 'partially_paid', 'overdue') AND i.issue_date <= @as_of::date
  AND (sqlc.narg(class_id)::uuid IS NULL OR e.class_id = sqlc.narg(class_id)::uuid)
  AND (sqlc.narg(section_id)::uuid IS NULL OR e.section_id = sqlc.narg(section_id)::uuid)
GROUP BY s.id, s.admission_no, s.full_name, c.name, c.sort, sec.name, g.full_name, g.phone
HAVING sum(i.balance_minor) >= @min_balance::bigint AND sum(i.balance_minor) > 0
ORDER BY balance DESC, s.full_name
LIMIT @lim;

-- name: RcFeeHeads :many
SELECT h.name AS fee_head, count(DISTINCT i.id)::int AS invoices,
       sum(l.gross_minor)::bigint AS gross, sum(l.discount_minor)::bigint AS discount, sum(l.net_minor)::bigint AS net
FROM invoice_lines l
JOIN invoices i ON i.id = l.invoice_id
LEFT JOIN fee_heads h ON h.id = l.fee_head_id
WHERE l.tenant_id = @tenant_id AND i.academic_year_id = @academic_year_id AND i.status NOT IN ('draft', 'void')
  AND i.issue_date BETWEEN @from_date::date AND @to_date::date
GROUP BY h.id, h.name, h.sort
ORDER BY h.sort NULLS LAST, h.name;

-- name: RcDiscounts :many
SELECT s.admission_no, s.full_name AS student, COALESCE(c.name, '') AS class, t.name AS discount,
       CASE WHEN d.percent_hundredths IS NOT NULL THEN round(d.percent_hundredths / 100.0, 2)::text || '%' ELSE '' END AS rate,
       d.amount_minor AS amount, d.valid_from, d.valid_to, d.status, COALESCE(d.reason, '') AS reason
FROM student_discounts d
JOIN students s ON s.id = d.student_id
JOIN discount_types t ON t.id = d.discount_type_id
LEFT JOIN enrollments e ON e.student_id = d.student_id AND e.academic_year_id = d.academic_year_id
LEFT JOIN classes c ON c.id = e.class_id
WHERE d.tenant_id = @tenant_id AND d.academic_year_id = @academic_year_id
  AND (sqlc.narg(status)::text IS NULL OR d.status = sqlc.narg(status)::text)
ORDER BY c.sort NULLS LAST, s.full_name
LIMIT @lim;

-- ── Exams ─────────────────────────────────────────────────────────────────────

-- name: RcExamSummary :many
SELECT c.name AS class, sec.name AS section, count(r.id)::int AS students,
       count(r.id) FILTER (WHERE r.result = 'pass')::int AS passed,
       count(r.id) FILTER (WHERE r.result = 'fail')::int AS failed,
       COALESCE(round(100.0 * count(r.id) FILTER (WHERE r.result = 'pass') / NULLIF(count(r.id), 0), 1), 0)::float8 AS pass_rate,
       COALESCE(round(avg(r.percentage), 1), 0)::float8 AS average,
       COALESCE(round(max(r.percentage), 1), 0)::float8 AS highest,
       COALESCE(round(min(r.percentage), 1), 0)::float8 AS lowest
FROM results r
JOIN classes c ON c.id = r.class_id
JOIN sections sec ON sec.id = r.section_id
WHERE r.tenant_id = @tenant_id AND r.exam_id = @exam_id
  AND (sqlc.narg(class_id)::uuid IS NULL OR r.class_id = sqlc.narg(class_id)::uuid)
GROUP BY c.name, c.sort, sec.name
ORDER BY c.sort, c.name, sec.name;

-- name: RcSubjectPerformance :many
SELECT c.name AS class, sub.name AS subject, count(rs.id)::int AS students,
       COALESCE(round(avg(rs.percentage), 1), 0)::float8 AS average,
       COALESCE(round(max(rs.percentage), 1), 0)::float8 AS highest,
       COALESCE(round(min(rs.percentage), 1), 0)::float8 AS lowest,
       count(rs.id) FILTER (WHERE rs.is_pass)::int AS passed,
       count(rs.id) FILTER (WHERE NOT rs.is_pass)::int AS failed,
       COALESCE(round(100.0 * count(rs.id) FILTER (WHERE rs.is_pass) / NULLIF(count(rs.id), 0), 1), 0)::float8 AS pass_rate
FROM result_subjects rs
JOIN results r ON r.id = rs.result_id
JOIN classes c ON c.id = r.class_id
JOIN subjects sub ON sub.id = rs.subject_id
WHERE rs.tenant_id = @tenant_id AND r.exam_id = @exam_id AND rs.mode = 'marks'
  AND (sqlc.narg(class_id)::uuid IS NULL OR r.class_id = sqlc.narg(class_id)::uuid)
GROUP BY c.name, c.sort, sub.name
ORDER BY c.sort, c.name, sub.name;

-- name: RcMeritList :many
SELECT * FROM (
    SELECT rank() OVER (PARTITION BY r.class_id ORDER BY r.percentage DESC NULLS LAST)::int AS position,
           s.full_name AS student, s.admission_no, c.name AS class, sec.name AS section,
           COALESCE(round(r.percentage, 1), 0)::float8 AS percentage, COALESCE(r.grade, '') AS grade, COALESCE(r.result, '') AS result,
           c.sort AS class_sort
    FROM results r
    JOIN enrollments e ON e.id = r.enrollment_id
    JOIN students s ON s.id = e.student_id
    JOIN classes c ON c.id = r.class_id
    JOIN sections sec ON sec.id = r.section_id
    WHERE r.tenant_id = @tenant_id AND r.exam_id = @exam_id
      AND (sqlc.narg(class_id)::uuid IS NULL OR r.class_id = sqlc.narg(class_id)::uuid)
) ranked
WHERE position <= @top::int
ORDER BY class_sort, class, position, student;

-- name: RcGradeDistribution :many
-- Students per overall grade and class for one exam (E6).
SELECT c.name AS class, COALESCE(r.grade, '')::text AS grade, count(*)::int AS students,
       round(100.0 * count(*) / NULLIF(sum(count(*)) OVER (PARTITION BY r.class_id), 0), 1)::float8 AS share
FROM results r
JOIN classes c ON c.id = r.class_id
WHERE r.tenant_id = @tenant_id AND r.exam_id = @exam_id AND r.result <> 'withheld' AND r.grade IS NOT NULL
  AND (sqlc.narg(class_id)::uuid IS NULL OR r.class_id = sqlc.narg(class_id)::uuid)
GROUP BY r.class_id, c.name, c.sort, r.grade
ORDER BY c.sort, c.name, min(r.percentage) DESC;

-- name: RcSubjectToppers :many
-- The best students in each subject and class for one exam (ties share a position).
SELECT * FROM (
    SELECT rank() OVER (PARTITION BY r.class_id, rs.subject_id ORDER BY rs.percentage DESC)::int AS position,
           c.name AS class, sub.name AS subject, s.full_name AS student, s.admission_no, COALESCE(sec.name, '')::text AS section,
           round(rs.percentage, 1)::float8 AS percentage, COALESCE(rs.grade, '')::text AS grade, c.sort AS class_sort
    FROM result_subjects rs
    JOIN results r ON r.id = rs.result_id
    JOIN enrollments e ON e.id = r.enrollment_id
    JOIN students s ON s.id = e.student_id
    JOIN classes c ON c.id = r.class_id
    JOIN subjects sub ON sub.id = rs.subject_id
    LEFT JOIN sections sec ON sec.id = r.section_id
    WHERE rs.tenant_id = @tenant_id AND r.exam_id = @exam_id AND rs.mode = 'marks' AND rs.status = 'sat'
      AND rs.percentage IS NOT NULL AND r.result <> 'withheld'
      AND (sqlc.narg(class_id)::uuid IS NULL OR r.class_id = sqlc.narg(class_id)::uuid)
) ranked
WHERE position <= @top::int
ORDER BY class_sort, class, subject, position, student;

-- name: RcTeacherResults :many
-- Results per teacher, class, section and subject for one exam (the section's primary subject teacher).
SELECT COALESCE(t.full_name, 'No teacher assigned')::text AS teacher, c.name AS class, COALESCE(sec.name, '')::text AS section,
       sub.name AS subject, count(*)::int AS students,
       COALESCE(round(avg(rs.percentage), 1), 0)::float8 AS average,
       count(*) FILTER (WHERE rs.is_pass)::int AS passed,
       COALESCE(round(100.0 * count(*) FILTER (WHERE rs.is_pass) / NULLIF(count(*), 0), 1), 0)::float8 AS pass_rate
FROM result_subjects rs
JOIN results r ON r.id = rs.result_id
JOIN classes c ON c.id = r.class_id
JOIN subjects sub ON sub.id = rs.subject_id
LEFT JOIN sections sec ON sec.id = r.section_id
LEFT JOIN LATERAL (
    SELECT e.full_name FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
    WHERE ta.section_id = r.section_id AND ta.subject_id = rs.subject_id
    ORDER BY (ta.role = 'primary') DESC, e.full_name LIMIT 1
) t ON true
WHERE rs.tenant_id = @tenant_id AND r.exam_id = @exam_id AND rs.mode = 'marks' AND rs.status IN ('sat', 'absent')
  AND rs.percentage IS NOT NULL AND r.result <> 'withheld'
  AND (sqlc.narg(class_id)::uuid IS NULL OR r.class_id = sqlc.narg(class_id)::uuid)
GROUP BY t.full_name, c.name, c.sort, sec.name, sub.name
ORDER BY t.full_name IS NULL, t.full_name, c.sort, c.name, sec.name, sub.name;

-- name: RcWeakStudents :many
-- Students who failed or scored under a percentage in one exam, weakest first, with the subjects they failed.
SELECT s.full_name AS student, s.admission_no, c.name AS class, COALESCE(sec.name, '')::text AS section,
       round(r.percentage, 1)::float8 AS percentage, r.result,
       COALESCE((SELECT string_agg(sub.name, ', ' ORDER BY sub.name) FROM result_subjects rs JOIN subjects sub ON sub.id = rs.subject_id
                 WHERE rs.result_id = r.id AND NOT rs.is_pass AND rs.status <> 'exempt'), '')::text AS failed_subjects,
       COALESCE(round(r.attendance_percent, 1)::text || '%', '—')::text AS attendance
FROM results r
JOIN enrollments e ON e.id = r.enrollment_id
JOIN students s ON s.id = e.student_id
JOIN classes c ON c.id = r.class_id
LEFT JOIN sections sec ON sec.id = r.section_id
WHERE r.tenant_id = @tenant_id AND r.exam_id = @exam_id AND r.result <> 'withheld'
  AND (r.result <> 'pass' OR r.percentage < @below::int)
  AND (sqlc.narg(class_id)::uuid IS NULL OR r.class_id = sqlc.narg(class_id)::uuid)
ORDER BY r.percentage, s.full_name
LIMIT @lim;

-- ── Staff ─────────────────────────────────────────────────────────────────────

-- name: RcStaffDirectory :many
SELECT e.employee_code AS code, e.full_name AS staff, COALESCE(d.name, '') AS department, COALESCE(g.name, '') AS designation,
       e.employment_type, e.is_teaching AS teaching, COALESCE(e.gender, '') AS gender, COALESCE(e.phone, '') AS phone,
       COALESCE(e.email::text, '') AS email, e.joining_date AS joined, e.status, e.custom_fields
FROM employees e
LEFT JOIN departments d ON d.id = e.department_id
LEFT JOIN designations g ON g.id = e.designation_id
WHERE e.tenant_id = @tenant_id AND e.deleted_at IS NULL
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(department_id)::uuid IS NULL OR e.department_id = sqlc.narg(department_id)::uuid)
  AND (sqlc.narg(status)::text IS NULL OR e.status = sqlc.narg(status)::text)
  AND (sqlc.narg(teaching)::bool IS NULL OR e.is_teaching = sqlc.narg(teaching)::bool)
ORDER BY d.name NULLS LAST, e.full_name
LIMIT @lim;

-- name: RcLeaveSummary :many
SELECT e.employee_code AS code, e.full_name AS staff, COALESCE(d.name, '') AS department, t.name AS leave_type,
       count(l.id)::int AS requests,
       COALESCE(sum(l.days) FILTER (WHERE l.status = 'approved'), 0)::float8 AS approved_days,
       count(l.id) FILTER (WHERE l.status = 'pending')::int AS pending
FROM leave_requests l
JOIN employees e ON e.id = l.employee_id
JOIN leave_types t ON t.id = l.leave_type_id
LEFT JOIN departments d ON d.id = e.department_id
WHERE l.tenant_id = @tenant_id AND l.requester_type = 'employee'
  AND l.from_date <= @to_date::date AND l.to_date >= @from_date::date
  AND l.status IN ('pending', 'approved')
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR l.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(leave_type_id)::uuid IS NULL OR l.leave_type_id = sqlc.narg(leave_type_id)::uuid)
GROUP BY e.id, e.employee_code, e.full_name, d.name, t.name, t.sort
ORDER BY e.full_name, t.sort
LIMIT @lim;

-- name: RcPayrollRegister :many
SELECT p.employee_code AS code, p.employee_name AS staff, COALESCE(p.designation_name, '') AS designation,
       p.payable_days::float8 AS payable_days, p.gross_minor AS gross, p.deductions_minor AS deductions, p.net_minor AS net,
       COALESCE(p.pay_mode, '') AS pay_mode, COALESCE(p.bank_name, '') AS bank, r.status AS run_status
FROM payslips p
JOIN payroll_runs r ON r.id = p.payroll_run_id
WHERE p.tenant_id = @tenant_id AND r.period = @period::date AND r.status <> 'draft'
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR r.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY p.employee_name
LIMIT @lim;

-- ── Admissions ────────────────────────────────────────────────────────────────

-- name: RcAdmissionFunnel :many
SELECT c.name AS class,
       (SELECT count(*) FROM admission_enquiries q WHERE q.class_id = c.id AND q.academic_year_id = @academic_year_id)::int AS enquiries,
       count(a.id)::int AS applications,
       count(a.id) FILTER (WHERE a.status IN ('accepted', 'enrolled'))::int AS accepted,
       count(a.id) FILTER (WHERE a.status = 'enrolled')::int AS enrolled,
       count(a.id) FILTER (WHERE a.status = 'waitlisted')::int AS waitlisted,
       count(a.id) FILTER (WHERE a.status = 'rejected')::int AS rejected,
       COALESCE(round(100.0 * count(a.id) FILTER (WHERE a.status = 'enrolled') / NULLIF(count(a.id), 0), 1), 0)::float8 AS conversion
FROM classes c
JOIN academic_years y ON y.id = @academic_year_id AND y.branch_id = c.branch_id
LEFT JOIN admission_applications a ON a.class_id = c.id AND a.academic_year_id = @academic_year_id
WHERE c.tenant_id = @tenant_id AND c.deleted_at IS NULL
GROUP BY c.id, c.name, c.sort
ORDER BY c.sort, c.name;

-- name: RcEnquirySources :many
SELECT q.source, count(*)::int AS enquiries,
       count(*) FILTER (WHERE q.status = 'applied')::int AS applied,
       count(*) FILTER (WHERE q.status = 'lost')::int AS lost,
       count(*) FILTER (WHERE q.status NOT IN ('applied', 'lost'))::int AS open,
       COALESCE(round(100.0 * count(*) FILTER (WHERE q.status = 'applied') / NULLIF(count(*), 0), 1), 0)::float8 AS conversion
FROM admission_enquiries q
WHERE q.tenant_id = @tenant_id AND q.created_at >= @from_ts AND q.created_at < @to_ts
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR q.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
GROUP BY q.source
ORDER BY enquiries DESC, q.source;

-- ── Library, transport, hostel, inventory ────────────────────────────────────

-- name: RcOverdueBooks :many
SELECT COALESCE(s.full_name, e.full_name, '') AS borrower,
       CASE WHEN i.student_id IS NOT NULL THEN 'student' ELSE 'staff' END AS borrower_type,
       COALESCE(s.admission_no, e.employee_code, '') AS borrower_no,
       b.title, c.accession_no, (i.issued_at AT TIME ZONE @tz::text)::date AS issued_on, i.due_on,
       (sqlc.arg(as_of)::date - i.due_on)::int AS days_overdue
FROM book_issues i
JOIN books b ON b.id = i.book_id
JOIN book_copies c ON c.id = i.copy_id
LEFT JOIN students s ON s.id = i.student_id
LEFT JOIN employees e ON e.id = i.employee_id
WHERE i.tenant_id = @tenant_id AND i.returned_at IS NULL AND i.due_on < @as_of::date
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR i.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY i.due_on, borrower
LIMIT @lim;

-- name: RcRiders :many
SELECT r.name AS route, st.name AS stop, COALESCE(to_char(st.pickup_time, 'HH24:MI'), '') AS pickup_time, s.full_name AS student, s.admission_no,
       COALESCE(c.name, '') AS class, COALESCE(sec.name, '') AS section, t.direction, COALESCE(g.phone, '') AS phone
FROM student_transport t
JOIN transport_routes r ON r.id = t.route_id
JOIN route_stops st ON st.id = t.route_stop_id
JOIN students s ON s.id = t.student_id
LEFT JOIN enrollments e ON e.student_id = t.student_id AND e.academic_year_id = t.academic_year_id AND e.status = 'active'
LEFT JOIN classes c ON c.id = e.class_id
LEFT JOIN sections sec ON sec.id = e.section_id
LEFT JOIN LATERAL (
    SELECT gu.phone FROM student_guardians sg JOIN guardians gu ON gu.id = sg.guardian_id
    WHERE sg.student_id = s.id ORDER BY sg.is_primary_contact DESC, sg.created_at LIMIT 1
) g ON true
WHERE t.tenant_id = @tenant_id AND t.academic_year_id = @academic_year_id
  AND t.from_date <= @as_of::date AND (t.to_date IS NULL OR t.to_date >= @as_of::date)
  AND (sqlc.narg(route_id)::uuid IS NULL OR t.route_id = sqlc.narg(route_id)::uuid)
ORDER BY r.name, st.sort, s.full_name
LIMIT @lim;

-- name: RcHostelOccupancy :many
SELECT h.name AS hostel, h.type, count(DISTINCT rm.id)::int AS rooms,
       COALESCE(sum(rm.capacity), 0)::int AS beds,
       (SELECT count(*) FROM hostel_allocations a WHERE a.hostel_id = h.id AND a.from_date <= @as_of::date
          AND (a.to_date IS NULL OR a.to_date >= @as_of::date))::int AS occupied
FROM hostels h
LEFT JOIN hostel_rooms rm ON rm.hostel_id = h.id AND rm.archived_at IS NULL
WHERE h.tenant_id = @tenant_id AND h.archived_at IS NULL
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR h.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
GROUP BY h.id, h.name, h.type
ORDER BY h.name;

-- name: RcStock :many
SELECT i.name AS item, COALESCE(i.sku, '') AS sku, COALESCE(cat.name, '') AS category, st.name AS store,
       COALESCE(b.qty, 0)::float8 AS qty, COALESCE(u.symbol, u.name, '') AS unit,
       COALESCE(i.reorder_level, 0)::float8 AS reorder_level, COALESCE(b.value_minor, 0)::bigint AS value,
       CASE WHEN COALESCE(b.qty, 0) <= 0 THEN 'out' WHEN COALESCE(b.qty, 0) <= COALESCE(i.reorder_level, 0) THEN 'low' ELSE 'ok' END AS stock_status
FROM inventory_items i
CROSS JOIN inventory_stores st
LEFT JOIN stock_balances b ON b.item_id = i.id AND b.store_id = st.id
LEFT JOIN inventory_categories cat ON cat.id = i.category_id
LEFT JOIN inventory_units u ON u.id = i.unit_id
WHERE i.tenant_id = @tenant_id AND st.tenant_id = @tenant_id AND i.active AND st.active
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR st.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(store_id)::uuid IS NULL OR st.id = sqlc.narg(store_id)::uuid)
  AND (b.id IS NOT NULL OR i.reorder_level > 0)
  AND (NOT @low_only::bool OR COALESCE(b.qty, 0) <= COALESCE(i.reorder_level, 0))
ORDER BY st.name, cat.name NULLS LAST, i.name
LIMIT @lim;
