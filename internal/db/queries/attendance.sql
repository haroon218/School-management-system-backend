-- M08 attendance. A register is a daily one (period_id NULL) or a lesson's (period mode). Day-level figures read
-- attendance_day_sessions: one register per section and date (daily first, else the earliest period).

-- name: AttTenantTimezone :one
SELECT timezone FROM tenants WHERE id = @tenant_id;

-- name: AttSetting :one
-- A setting's value for a branch (branch override first, then tenant-wide).
SELECT value FROM settings
WHERE tenant_id = @tenant_id AND key = @key AND (branch_id = sqlc.narg(branch_id) OR branch_id IS NULL)
ORDER BY branch_id NULLS LAST LIMIT 1;

-- name: AttSection :one
SELECT s.id, s.name, s.class_id, c.name AS class_name, c.branch_id, s.academic_year_id,
       y.name AS year_name, y.start_date, y.end_date, y.status AS year_status
FROM sections s
JOIN classes c ON c.id = s.class_id
JOIN academic_years y ON y.id = s.academic_year_id
WHERE s.tenant_id = @tenant_id AND s.id = @id AND c.deleted_at IS NULL;

-- name: AttIsSectionTeacher :one
-- Whether the user is the section's class teacher or teaches a subject in it.
SELECT EXISTS (
    SELECT 1 FROM employees e
    WHERE e.tenant_id = @tenant_id AND e.user_id = @user_id AND e.deleted_at IS NULL
      AND (EXISTS (SELECT 1 FROM sections s WHERE s.id = @section_id AND s.class_teacher_id = e.id)
           OR EXISTS (SELECT 1 FROM teacher_assignments ta WHERE ta.section_id = @section_id AND ta.employee_id = e.id))
)::bool;

-- name: AttRoster :many
-- Students in a section at any time in [from_date, to_date], plus anyone already marked there in that range.
SELECT st.id, st.admission_no, st.full_name, st.photo_file_id, COALESCE(min(en.roll_no), '')::text AS roll_no
FROM students st
JOIN enrollments en ON en.student_id = st.id AND en.section_id = @section_id
WHERE st.tenant_id = @tenant_id AND st.deleted_at IS NULL
  AND ((en.enrolled_on <= @to_date AND (en.left_on IS NULL OR en.left_on >= @from_date)
        AND (en.status <> 'transferred' OR en.left_on IS NOT NULL))
       OR EXISTS (SELECT 1 FROM attendance_records r JOIN attendance_sessions ss ON ss.id = r.session_id
                  WHERE r.student_id = st.id AND ss.section_id = @section_id
                    AND r.date BETWEEN @from_date AND @to_date))
GROUP BY st.id, st.admission_no, st.full_name, st.photo_file_id
ORDER BY min(en.roll_no) IS NULL, lpad(min(en.roll_no), 12, '0'), st.full_name;

-- name: AttGetSession :one
SELECT s.id, s.taken_by, s.taken_at, s.updated_by, s.updated_at, s.is_locked,
       COALESCE((SELECT u.full_name FROM users u WHERE u.id = s.taken_by), '')::text AS taken_by_name
FROM attendance_sessions s
WHERE s.tenant_id = @tenant_id AND s.section_id = @section_id AND s.date = @date
  AND s.period_id IS NOT DISTINCT FROM sqlc.narg(period_id)::uuid;

-- name: AttInsertSession :exec
INSERT INTO attendance_sessions (id, tenant_id, branch_id, academic_year_id, section_id, date, period_id, subject_id,
                                 taken_by, taken_at, updated_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @section_id, @date, @period_id, @subject_id,
        @taken_by, @taken_at, @taken_by);

-- name: AttTouchSession :exec
UPDATE attendance_sessions SET updated_by = @updated_by, updated_at = now() WHERE tenant_id = @tenant_id AND id = @id;

-- name: AttSessionRecords :many
SELECT student_id, status, remarks FROM attendance_records WHERE tenant_id = @tenant_id AND session_id = @session_id;

-- name: AttUpsertRecords :exec
INSERT INTO attendance_records (id, tenant_id, session_id, student_id, date, status, remarks)
SELECT u.id, @tenant_id::uuid, @session_id::uuid, u.student_id, @date::date, u.status, NULLIF(u.remarks, '')
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@student_ids::uuid[]) AS student_id,
             unnest(@statuses::text[]) AS status, unnest(@remarks::text[]) AS remarks) u
ON CONFLICT (session_id, student_id) DO UPDATE SET status = EXCLUDED.status, remarks = EXCLUDED.remarks
WHERE attendance_records.status IS DISTINCT FROM EXCLUDED.status
   OR attendance_records.remarks IS DISTINCT FROM EXCLUDED.remarks;

-- name: AttSectionRecords :many
SELECT r.student_id, r.date, r.status FROM attendance_records r
JOIN attendance_day_sessions s ON s.id = r.session_id
WHERE r.tenant_id = @tenant_id AND s.section_id = @section_id
  AND r.date BETWEEN @from_date AND @to_date;

-- name: AttSectionSessionDates :many
SELECT date FROM attendance_day_sessions
WHERE tenant_id = @tenant_id AND section_id = @section_id AND date BETWEEN @from_date AND @to_date;

-- name: AttStudent :one
SELECT id, branch_id, admission_no, full_name FROM students WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: AttStudentYears :many
-- The student's enrolled years, latest first.
SELECT y.id, y.name, y.start_date, y.end_date, y.status FROM enrollments en
JOIN academic_years y ON y.id = en.academic_year_id
WHERE en.tenant_id = @tenant_id AND en.student_id = @student_id
GROUP BY y.id, y.name, y.start_date, y.end_date, y.status
ORDER BY y.start_date DESC;

-- name: AttStudentMonthly :many
SELECT date_trunc('month', r.date)::date AS month, r.status, count(*)::int AS days
FROM attendance_records r JOIN attendance_day_sessions s ON s.id = r.session_id
WHERE r.tenant_id = @tenant_id AND r.student_id = @student_id AND s.academic_year_id = @academic_year_id
GROUP BY 1, 2 ORDER BY 1;

-- name: AttStudentAbsences :many
-- Latest days the student was not simply present.
SELECT r.date, r.status, r.remarks FROM attendance_records r JOIN attendance_day_sessions s ON s.id = r.session_id
WHERE r.tenant_id = @tenant_id AND r.student_id = @student_id
  AND s.academic_year_id = @academic_year_id AND r.status <> 'present'
ORDER BY r.date DESC LIMIT 20;

-- name: AttDailySections :many
-- Every section of a branch whose academic year covers the date, with its active headcount and register.
SELECT s.id, s.name, c.id AS class_id, c.name AS class_name,
       (SELECT count(*) FROM enrollments en WHERE en.section_id = s.id AND en.status = 'active' AND en.enrolled_on <= @date)::int AS students,
       ses.id AS session_id, ses.taken_at
FROM sections s
JOIN classes c ON c.id = s.class_id AND c.deleted_at IS NULL
JOIN academic_years y ON y.id = s.academic_year_id
LEFT JOIN attendance_day_sessions ses ON ses.section_id = s.id AND ses.date = @date
WHERE s.tenant_id = @tenant_id AND c.branch_id = @branch_id AND y.start_date <= @date AND y.end_date >= @date
ORDER BY c.sort, c.name, s.name;

-- name: AttDailyCounts :many
SELECT s.section_id, r.status, count(*)::int AS n
FROM attendance_records r JOIN attendance_day_sessions s ON s.id = r.session_id
WHERE r.tenant_id = @tenant_id AND s.branch_id = @branch_id AND s.date = @date
GROUP BY 1, 2;

-- name: AttStaffDay :many
-- Staff of a branch on a date (employed that day) with their mark, if any.
SELECT e.id, e.employee_code, e.full_name, COALESCE(d.name, '')::text AS designation_name,
       sa.status, sa.remarks, COALESCE(sa.early_leave, false)::bool AS early_leave,
       COALESCE(sa.overtime_minutes, 0)::int AS overtime_minutes
FROM employees e
LEFT JOIN designations d ON d.id = e.designation_id
LEFT JOIN staff_attendance sa ON sa.employee_id = e.id AND sa.date = @date
WHERE e.tenant_id = @tenant_id AND e.branch_id = @branch_id AND e.deleted_at IS NULL
  AND (sa.id IS NOT NULL OR (e.joining_date <= @date AND (e.exit_date IS NULL OR e.exit_date >= @date)
                             AND e.status IN ('active', 'on_leave')))
ORDER BY e.full_name, e.id;

-- name: AttUpsertStaff :exec
INSERT INTO staff_attendance (id, tenant_id, branch_id, employee_id, date, status, remarks, marked_by, early_leave, overtime_minutes)
SELECT u.id, @tenant_id::uuid, @branch_id::uuid, u.employee_id, @date::date, u.status, NULLIF(u.remarks, ''), @marked_by::uuid,
       u.early_leave, u.overtime_minutes
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@employee_ids::uuid[]) AS employee_id,
             unnest(@statuses::text[]) AS status, unnest(@remarks::text[]) AS remarks,
             unnest(@early_leaves::bool[]) AS early_leave, unnest(@overtime_minutes::int[]) AS overtime_minutes) u
ON CONFLICT (employee_id, date) DO UPDATE SET status = EXCLUDED.status, remarks = EXCLUDED.remarks, marked_by = EXCLUDED.marked_by,
    early_leave = EXCLUDED.early_leave, overtime_minutes = EXCLUDED.overtime_minutes
WHERE staff_attendance.status IS DISTINCT FROM EXCLUDED.status
   OR staff_attendance.remarks IS DISTINCT FROM EXCLUDED.remarks
   OR staff_attendance.early_leave IS DISTINCT FROM EXCLUDED.early_leave
   OR staff_attendance.overtime_minutes IS DISTINCT FROM EXCLUDED.overtime_minutes;

-- name: AttSectionLessons :many
-- The section's lessons on a date from the timetable in effect, with the teacher taking them (the substitute if
-- cover is arranged) and the lesson's register, if taken.
WITH cur AS (
    SELECT t.id FROM timetables t
    WHERE t.tenant_id = @tenant_id AND t.section_id = @section_id AND t.status IN ('published', 'archived')
      AND t.effective_from <= @date::date
    ORDER BY t.version DESC LIMIT 1
)
SELECT sl.id AS slot_id, sl.period_id, p.name AS period_name,
       to_char(p.start_time, 'HH24:MI')::text AS start_time, to_char(p.end_time, 'HH24:MI')::text AS end_time,
       sl.subject_id, COALESCE(sub.name, '')::text AS subject_name,
       COALESCE(su.substitute_employee_id, sl.employee_id, '00000000-0000-0000-0000-000000000000'::uuid) AS teacher_id, -- uuid.Nil = none
       COALESCE(se.full_name, e.full_name, '')::text AS teacher_name,
       COALESCE(se.user_id, e.user_id) AS teacher_user_id,
       (su.id IS NOT NULL)::bool AS substituted,
       ses.id AS session_id
FROM timetable_slots sl
JOIN cur ON cur.id = sl.timetable_id
JOIN periods p ON p.id = sl.period_id
LEFT JOIN subjects sub ON sub.id = sl.subject_id
LEFT JOIN substitutions su ON su.timetable_slot_id = sl.id AND su.date = @date::date
LEFT JOIN employees e ON e.id = sl.employee_id
LEFT JOIN employees se ON se.id = su.substitute_employee_id
LEFT JOIN attendance_sessions ses ON ses.section_id = sqlc.arg(section_id) AND ses.date = @date::date AND ses.period_id = sl.period_id
WHERE sl.weekday = extract(dow FROM @date::date)::smallint
ORDER BY p.start_time;

-- name: AttMarkStaffLeave :exec
-- Approved leave (D047): the days are marked `leave`, replacing any mark.
INSERT INTO staff_attendance (id, tenant_id, branch_id, employee_id, date, status, remarks, marked_by)
SELECT u.id, @tenant_id::uuid, @branch_id::uuid, @employee_id::uuid, u.date, 'leave', NULLIF(@remarks::text, ''), @marked_by::uuid
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@dates::date[]) AS date) u
ON CONFLICT (employee_id, date) DO UPDATE SET status = 'leave', remarks = EXCLUDED.remarks, marked_by = EXCLUDED.marked_by,
    early_leave = false, overtime_minutes = 0;

-- name: AttClearStaffLeave :exec
-- A cancelled leave takes its `leave` marks back off (other marks stay).
DELETE FROM staff_attendance
WHERE tenant_id = @tenant_id AND employee_id = @employee_id AND date = ANY(@dates::date[]) AND status = 'leave';

-- ── Families ──

-- name: AttGuardianOf :one
SELECT EXISTS (SELECT 1 FROM student_guardians sg JOIN guardians g ON g.id = sg.guardian_id
               JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id AND m.status = 'active'
               WHERE sg.tenant_id = @tenant_id AND sg.student_id = @student_id AND g.user_id = @user_id)::bool;

-- name: AttStudentDays :many
-- A student's day-level marks in a date range.
SELECT r.date, r.status, r.remarks FROM attendance_records r JOIN attendance_day_sessions s ON s.id = r.session_id
WHERE r.tenant_id = @tenant_id AND r.student_id = @student_id AND r.date BETWEEN @from_date AND @to_date
ORDER BY r.date;
