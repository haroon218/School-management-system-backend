-- M09 timetable. Times travel as 'HH:MM' text. The three slot queries (TtSlots, TtEffectiveSlots,
-- TtSlotsByIDs) return identical columns so the service converts their rows to one type.

-- name: TtYear :one
SELECT id, branch_id, name, status FROM academic_years WHERE tenant_id = @tenant_id AND id = @id;

-- name: TtSchedules :many
SELECT id, branch_id, academic_year_id, name, weekdays::smallint[] AS weekdays, updated_at
FROM bell_schedules
WHERE tenant_id = @tenant_id AND branch_id = @branch_id AND academic_year_id = @academic_year_id
ORDER BY weekdays[1] NULLS LAST, lower(name);

-- name: TtGetSchedule :one
SELECT id, branch_id, academic_year_id, name, weekdays::smallint[] AS weekdays, updated_at
FROM bell_schedules WHERE tenant_id = @tenant_id AND id = @id;

-- name: TtPeriods :many
SELECT id, bell_schedule_id, name, to_char(start_time, 'HH24:MI')::text AS start_time,
       to_char(end_time, 'HH24:MI')::text AS end_time, is_break, sort
FROM periods
WHERE tenant_id = @tenant_id AND bell_schedule_id = ANY(@schedule_ids::uuid[])
ORDER BY sort, start_time;

-- name: TtInsertSchedule :exec
INSERT INTO bell_schedules (id, tenant_id, branch_id, academic_year_id, name, weekdays, created_by, updated_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @name, @weekdays::smallint[], @created_by, @created_by);

-- name: TtUpdateSchedule :exec
UPDATE bell_schedules SET name = @name, weekdays = @weekdays::smallint[], updated_by = @updated_by, updated_at = now()
WHERE tenant_id = @tenant_id AND id = @id;

-- name: TtDeleteSchedule :exec
DELETE FROM bell_schedules WHERE tenant_id = @tenant_id AND id = @id;

-- name: TtUpsertPeriods :exec
INSERT INTO periods (id, tenant_id, bell_schedule_id, name, start_time, end_time, is_break, sort)
SELECT u.id, @tenant_id::uuid, @bell_schedule_id::uuid, u.name, u.start_time::time, u.end_time::time, u.is_break, u.sort
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@names::text[]) AS name, unnest(@start_times::text[]) AS start_time,
             unnest(@end_times::text[]) AS end_time, unnest(@is_breaks::bool[]) AS is_break,
             unnest(@sorts::int[]) AS sort) u
ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, start_time = EXCLUDED.start_time, end_time = EXCLUDED.end_time,
    is_break = EXCLUDED.is_break, sort = EXCLUDED.sort, updated_at = now()
WHERE periods.bell_schedule_id = EXCLUDED.bell_schedule_id;

-- name: TtPeriodsInUse :many
-- Which of these periods a timetable slot or an attendance register points at.
SELECT p.id FROM periods p
WHERE p.tenant_id = @tenant_id AND p.id = ANY(@ids::uuid[])
  AND (EXISTS (SELECT 1 FROM timetable_slots s WHERE s.period_id = p.id)
       OR EXISTS (SELECT 1 FROM attendance_sessions a WHERE a.period_id = p.id));

-- name: TtDeletePeriods :exec
DELETE FROM periods WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]);

-- name: TtSection :one
SELECT s.id, s.name, s.class_id, c.name AS class_name, c.branch_id, s.academic_year_id,
       y.name AS year_name, y.status AS year_status
FROM sections s
JOIN classes c ON c.id = s.class_id
JOIN academic_years y ON y.id = s.academic_year_id
WHERE s.tenant_id = @tenant_id AND s.id = @id AND c.deleted_at IS NULL;

-- name: TtTimetables :many
SELECT t.id, t.version, t.status, t.effective_from, t.published_at, t.updated_at,
       COALESCE((SELECT u.full_name FROM users u WHERE u.id = t.published_by), '')::text AS published_by_name
FROM timetables t
WHERE t.tenant_id = @tenant_id AND t.section_id = @section_id
ORDER BY t.version DESC;

-- name: TtInsertTimetable :one
INSERT INTO timetables (id, tenant_id, branch_id, academic_year_id, section_id, version, created_by, updated_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @section_id,
        (SELECT COALESCE(max(version), 0) + 1 FROM timetables WHERE section_id = @section_id), @created_by, @created_by)
RETURNING version;

-- name: TtTouchTimetable :exec
UPDATE timetables SET updated_by = @updated_by, updated_at = now() WHERE tenant_id = @tenant_id AND id = @id;

-- name: TtDeleteTimetable :exec
DELETE FROM timetables WHERE tenant_id = @tenant_id AND id = @id AND status = 'draft';

-- name: TtArchivePublished :exec
UPDATE timetables SET status = 'archived', updated_at = now()
WHERE tenant_id = @tenant_id AND section_id = @section_id AND status = 'published';

-- name: TtPublish :exec
UPDATE timetables SET status = 'published', effective_from = @effective_from, published_at = now(),
    published_by = @published_by, updated_by = @published_by, updated_at = now()
WHERE tenant_id = @tenant_id AND id = @id AND status = 'draft';

-- name: TtDeleteSlots :exec
DELETE FROM timetable_slots WHERE tenant_id = @tenant_id AND timetable_id = @timetable_id;

-- name: TtInsertSlots :exec
-- uuid.Nil in subject/employee/room ids means "none".
INSERT INTO timetable_slots (id, tenant_id, timetable_id, weekday, period_id, subject_id, employee_id, room_id)
SELECT u.id, @tenant_id::uuid, @timetable_id::uuid, u.weekday, u.period_id,
       NULLIF(u.subject_id, '00000000-0000-0000-0000-000000000000'::uuid),
       NULLIF(u.employee_id, '00000000-0000-0000-0000-000000000000'::uuid),
       NULLIF(u.room_id, '00000000-0000-0000-0000-000000000000'::uuid)
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@weekdays::smallint[]) AS weekday,
             unnest(@period_ids::uuid[]) AS period_id, unnest(@subject_ids::uuid[]) AS subject_id,
             unnest(@employee_ids::uuid[]) AS employee_id, unnest(@room_ids::uuid[]) AS room_id) u;

-- name: TtSlots :many
SELECT sl.id, sl.timetable_id, sl.weekday, sl.period_id, p.name AS period_name,
       to_char(p.start_time, 'HH24:MI')::text AS start_time, to_char(p.end_time, 'HH24:MI')::text AS end_time,
       t.section_id, sec.name AS section_name, c.name AS class_name,
       sl.subject_id, COALESCE(sub.name, '')::text AS subject_name, sub.color AS subject_color,
       sl.employee_id, COALESCE(e.full_name, '')::text AS employee_name,
       sl.room_id, COALESCE(r.name, '')::text AS room_name
FROM timetable_slots sl
JOIN periods p ON p.id = sl.period_id
JOIN timetables t ON t.id = sl.timetable_id
JOIN sections sec ON sec.id = t.section_id
JOIN classes c ON c.id = sec.class_id
LEFT JOIN subjects sub ON sub.id = sl.subject_id
LEFT JOIN employees e ON e.id = sl.employee_id
LEFT JOIN rooms r ON r.id = sl.room_id
WHERE sl.tenant_id = @tenant_id AND sl.timetable_id = ANY(@timetable_ids::uuid[])
ORDER BY sl.weekday, p.start_time;

-- name: TtEffectiveSlots :many
-- Slots of the timetables in effect on a date (per section: the newest published or archived version whose
-- effective_from <= date), filtered by teacher, room, branch and weekday.
WITH cur AS (
    SELECT DISTINCT ON (section_id) id FROM timetables
    WHERE tenant_id = @tenant_id AND status IN ('published', 'archived') AND effective_from <= @date::date
    ORDER BY section_id, version DESC
)
SELECT sl.id, sl.timetable_id, sl.weekday, sl.period_id, p.name AS period_name,
       to_char(p.start_time, 'HH24:MI')::text AS start_time, to_char(p.end_time, 'HH24:MI')::text AS end_time,
       t.section_id, sec.name AS section_name, c.name AS class_name,
       sl.subject_id, COALESCE(sub.name, '')::text AS subject_name, sub.color AS subject_color,
       sl.employee_id, COALESCE(e.full_name, '')::text AS employee_name,
       sl.room_id, COALESCE(r.name, '')::text AS room_name
FROM timetable_slots sl
JOIN cur ON cur.id = sl.timetable_id
JOIN periods p ON p.id = sl.period_id
JOIN timetables t ON t.id = sl.timetable_id
JOIN sections sec ON sec.id = t.section_id
JOIN classes c ON c.id = sec.class_id
LEFT JOIN subjects sub ON sub.id = sl.subject_id
LEFT JOIN employees e ON e.id = sl.employee_id
LEFT JOIN rooms r ON r.id = sl.room_id
WHERE sl.tenant_id = @tenant_id
  AND (sqlc.narg(employee_id)::uuid IS NULL OR sl.employee_id = sqlc.narg(employee_id))
  AND (sqlc.narg(room_id)::uuid IS NULL OR sl.room_id = sqlc.narg(room_id))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR t.branch_id = sqlc.narg(branch_id))
  AND (sqlc.narg(weekday)::smallint IS NULL OR sl.weekday = sqlc.narg(weekday))
  AND (sqlc.narg(section_id)::uuid IS NULL OR t.section_id = sqlc.narg(section_id))
ORDER BY sl.weekday, p.start_time, c.name, sec.name;

-- name: TtSlotsByIDs :many
SELECT sl.id, sl.timetable_id, sl.weekday, sl.period_id, p.name AS period_name,
       to_char(p.start_time, 'HH24:MI')::text AS start_time, to_char(p.end_time, 'HH24:MI')::text AS end_time,
       t.section_id, sec.name AS section_name, c.name AS class_name,
       sl.subject_id, COALESCE(sub.name, '')::text AS subject_name, sub.color AS subject_color,
       sl.employee_id, COALESCE(e.full_name, '')::text AS employee_name,
       sl.room_id, COALESCE(r.name, '')::text AS room_name
FROM timetable_slots sl
JOIN periods p ON p.id = sl.period_id
JOIN timetables t ON t.id = sl.timetable_id
JOIN sections sec ON sec.id = t.section_id
JOIN classes c ON c.id = sec.class_id
LEFT JOIN subjects sub ON sub.id = sl.subject_id
LEFT JOIN employees e ON e.id = sl.employee_id
LEFT JOIN rooms r ON r.id = sl.room_id
WHERE sl.tenant_id = @tenant_id AND sl.id = ANY(@ids::uuid[])
ORDER BY sl.weekday, p.start_time;

-- name: TtConflicts :many
-- Slots of a timetable that clash with another section's published timetable (open years only): the same
-- teacher or room on the same weekday in overlapping times.
SELECT a.weekday, a.period_id, k.kind::text AS kind, os.id AS other_section_id, os.name AS other_section_name,
       oc.name AS other_class_name, bp.name AS other_period_name
FROM timetable_slots a
JOIN periods ap ON ap.id = a.period_id
JOIN timetables at ON at.id = a.timetable_id
CROSS JOIN (VALUES ('teacher'), ('room')) AS k(kind)
JOIN timetable_slots b ON b.tenant_id = a.tenant_id AND b.weekday = a.weekday AND (
        (k.kind = 'teacher' AND a.employee_id IS NOT NULL AND b.employee_id = a.employee_id)
     OR (k.kind = 'room' AND a.room_id IS NOT NULL AND b.room_id = a.room_id))
JOIN timetables bt ON bt.id = b.timetable_id AND bt.status = 'published' AND bt.section_id <> at.section_id
JOIN academic_years y ON y.id = bt.academic_year_id AND y.status <> 'closed'
JOIN periods bp ON bp.id = b.period_id AND bp.start_time < ap.end_time AND ap.start_time < bp.end_time
JOIN sections os ON os.id = bt.section_id
JOIN classes oc ON oc.id = os.class_id
WHERE a.tenant_id = @tenant_id AND a.timetable_id = @timetable_id
ORDER BY a.weekday, ap.start_time, k.kind;

-- name: TtSubjectLoad :many
-- The class's subjects with their weekly target and how many slots the timetable gives them.
SELECT cs.subject_id, sub.name AS subject_name, cs.periods_per_week,
       (SELECT count(*) FROM timetable_slots sl WHERE sl.timetable_id = @timetable_id AND sl.subject_id = cs.subject_id)::int AS scheduled
FROM class_subjects cs
JOIN subjects sub ON sub.id = cs.subject_id
WHERE cs.tenant_id = @tenant_id AND cs.class_id = @class_id AND cs.academic_year_id = @academic_year_id
ORDER BY cs.sort, sub.name;

-- name: TtActiveEmployees :many
SELECT id, branch_id, full_name FROM employees
WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]) AND deleted_at IS NULL AND status IN ('active', 'on_leave');

-- name: TtBranchRooms :many
SELECT id FROM rooms WHERE tenant_id = @tenant_id AND branch_id = @branch_id AND id = ANY(@ids::uuid[]) AND deleted_at IS NULL;

-- name: TtEmployee :one
SELECT id, branch_id, full_name, employee_code FROM employees WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: TtRoom :one
SELECT r.id, r.branch_id, r.name, r.code, r.capacity FROM rooms r
WHERE r.tenant_id = @tenant_id AND r.id = @id AND r.deleted_at IS NULL;

-- name: TtTimetableInEffect :one
SELECT id FROM timetables
WHERE tenant_id = @tenant_id AND section_id = @section_id AND status IN ('published', 'archived') AND effective_from <= @date::date
ORDER BY version DESC LIMIT 1;

-- name: TtSlotOwner :one
SELECT sl.id, sl.timetable_id, sl.weekday, sl.employee_id, sl.subject_id, t.section_id, t.branch_id
FROM timetable_slots sl JOIN timetables t ON t.id = sl.timetable_id
WHERE sl.tenant_id = @tenant_id AND sl.id = @id;

-- name: TtSubstitutions :many
-- Substitutions in a branch between two dates, optionally only those a teacher gives away or covers.
SELECT su.id, su.date, su.timetable_slot_id, su.original_employee_id, su.substitute_employee_id, su.reason,
       COALESCE(oe.full_name, '')::text AS original_employee_name, se.full_name AS substitute_employee_name
FROM substitutions su
JOIN employees se ON se.id = su.substitute_employee_id
LEFT JOIN employees oe ON oe.id = su.original_employee_id
WHERE su.tenant_id = @tenant_id AND su.date BETWEEN @from_date AND @to_date
  AND (sqlc.narg(branch_id)::uuid IS NULL OR su.branch_id = sqlc.narg(branch_id))
  AND (sqlc.narg(employee_id)::uuid IS NULL OR su.original_employee_id = sqlc.narg(employee_id)
       OR su.substitute_employee_id = sqlc.narg(employee_id))
ORDER BY su.date;

-- name: TtInsertSubstitution :exec
INSERT INTO substitutions (id, tenant_id, branch_id, date, timetable_slot_id, original_employee_id,
                           substitute_employee_id, reason, created_by)
VALUES (@id, @tenant_id, @branch_id, @date, @timetable_slot_id, @original_employee_id, @substitute_employee_id,
        @reason, @created_by)
ON CONFLICT (timetable_slot_id, date) DO UPDATE SET substitute_employee_id = EXCLUDED.substitute_employee_id,
    reason = EXCLUDED.reason, created_by = EXCLUDED.created_by;

-- name: TtGetSubstitution :one
SELECT id, branch_id, date, timetable_slot_id, original_employee_id, substitute_employee_id, reason
FROM substitutions WHERE tenant_id = @tenant_id AND id = @id;

-- name: TtDeleteSubstitution :exec
DELETE FROM substitutions WHERE tenant_id = @tenant_id AND id = @id;

-- name: TtAbsentStaff :many
SELECT sa.employee_id, e.full_name, sa.status FROM staff_attendance sa
JOIN employees e ON e.id = sa.employee_id
WHERE sa.tenant_id = @tenant_id AND sa.branch_id = @branch_id AND sa.date = @date AND sa.status IN ('absent', 'leave')
ORDER BY e.full_name;

-- name: TtBranchTeachers :many
-- Active staff of a branch who teach (an assignment in an open year or a timetable slot), with their subjects.
SELECT e.id, e.full_name,
       COALESCE(array_agg(DISTINCT ta.subject_id) FILTER (WHERE ta.subject_id IS NOT NULL), '{}')::uuid[] AS subject_ids
FROM employees e
LEFT JOIN teacher_assignments ta ON ta.employee_id = e.id
WHERE e.tenant_id = @tenant_id AND e.branch_id = @branch_id AND e.deleted_at IS NULL AND e.status = 'active'
  AND (ta.id IS NOT NULL OR EXISTS (SELECT 1 FROM timetable_slots sl WHERE sl.employee_id = e.id))
GROUP BY e.id, e.full_name
ORDER BY e.full_name;

-- name: TtScheduleWeekdaysUsed :many
-- Weekdays on which some timetable slot uses one of the schedule's periods.
SELECT DISTINCT sl.weekday FROM timetable_slots sl JOIN periods p ON p.id = sl.period_id
WHERE p.tenant_id = @tenant_id AND p.bell_schedule_id = @bell_schedule_id
ORDER BY sl.weekday;

-- name: TtLookupSections :many
SELECT s.id, s.name, c.id AS class_id, c.name AS class_name
FROM sections s JOIN classes c ON c.id = s.class_id AND c.deleted_at IS NULL
WHERE s.tenant_id = @tenant_id AND c.branch_id = @branch_id AND s.academic_year_id = @academic_year_id
ORDER BY c.sort, c.name, s.name;

-- name: TtLookupStaff :many
-- Active staff of a branch; teaches = has a teacher assignment this year.
SELECT e.id, e.full_name, e.employee_code,
       EXISTS (SELECT 1 FROM teacher_assignments ta WHERE ta.employee_id = e.id AND ta.academic_year_id = @academic_year_id)::bool AS teaches
FROM employees e
WHERE e.tenant_id = @tenant_id AND e.branch_id = @branch_id AND e.deleted_at IS NULL AND e.status IN ('active', 'on_leave')
ORDER BY e.full_name;

-- name: TtLookupRooms :many
SELECT id, name, code FROM rooms WHERE tenant_id = @tenant_id AND branch_id = @branch_id AND deleted_at IS NULL ORDER BY code;

-- name: TtLookupAssignments :many
SELECT ta.section_id, ta.subject_id, ta.employee_id FROM teacher_assignments ta
JOIN sections s ON s.id = ta.section_id JOIN classes c ON c.id = s.class_id
WHERE ta.tenant_id = @tenant_id AND ta.academic_year_id = @academic_year_id AND c.branch_id = @branch_id
ORDER BY ta.role = 'primary' DESC;

-- ── Families ──

-- name: TtChildSection :one
-- The section a guardian's child is in now (latest active enrolment with a section); no rows when the caller isn't
-- an active guardian of the student.
SELECT st.id AS student_id, st.full_name, sec.id AS section_id, sec.name AS section_name, c.name AS class_name,
       c.branch_id
FROM students st
JOIN enrollments en ON en.student_id = st.id AND en.status = 'active' AND en.section_id IS NOT NULL
JOIN sections sec ON sec.id = en.section_id
JOIN classes c ON c.id = sec.class_id
WHERE st.tenant_id = @tenant_id AND st.id = @student_id AND st.deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM student_guardians sg JOIN guardians g ON g.id = sg.guardian_id
              JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id AND m.status = 'active'
              WHERE sg.tenant_id = @tenant_id AND sg.student_id = st.id AND g.user_id = @user_id)
ORDER BY en.enrolled_on DESC LIMIT 1;

-- name: TtGuardianOf :one
SELECT EXISTS (SELECT 1 FROM student_guardians sg JOIN guardians g ON g.id = sg.guardian_id
               JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id AND m.status = 'active'
               WHERE sg.tenant_id = @tenant_id AND sg.student_id = @student_id AND g.user_id = @user_id)::bool;

-- ── 5.12 Constraints and generation (D088) ──

-- name: TtBusySlots :many
-- Lessons in other sections' published timetables (open years) for these teachers or this room, with times.
SELECT sl.employee_id, sl.room_id, sl.weekday,
       to_char(p.start_time, 'HH24:MI')::text AS start_time, to_char(p.end_time, 'HH24:MI')::text AS end_time
FROM timetable_slots sl
JOIN timetables t ON t.id = sl.timetable_id AND t.status = 'published'
JOIN academic_years y ON y.id = t.academic_year_id AND y.status <> 'closed'
JOIN periods p ON p.id = sl.period_id
WHERE sl.tenant_id = @tenant_id AND t.section_id <> @section_id
  AND (sl.employee_id = ANY(@employee_ids::uuid[]) OR (sqlc.narg(room_id)::uuid IS NOT NULL AND sl.room_id = sqlc.narg(room_id)));

-- name: TtConstraints :many
SELECT employee_id, max_periods_per_day, note FROM teacher_constraints
WHERE tenant_id = @tenant_id AND employee_id = ANY(@employee_ids::uuid[]);

-- name: TtUnavailable :many
SELECT u.employee_id, u.weekday, u.period_id, p.name AS period_name,
       to_char(p.start_time, 'HH24:MI')::text AS start_time, to_char(p.end_time, 'HH24:MI')::text AS end_time
FROM teacher_unavailable_periods u
JOIN periods p ON p.id = u.period_id
WHERE u.tenant_id = @tenant_id AND u.employee_id = ANY(@employee_ids::uuid[])
ORDER BY u.weekday, p.start_time;

-- name: TtUpsertConstraint :exec
INSERT INTO teacher_constraints (id, tenant_id, employee_id, max_periods_per_day, note, updated_by)
VALUES (@id, @tenant_id, @employee_id, @max_periods_per_day, @note, @updated_by)
ON CONFLICT (employee_id) DO UPDATE
SET max_periods_per_day = EXCLUDED.max_periods_per_day, note = EXCLUDED.note, updated_by = EXCLUDED.updated_by;

-- name: TtDeleteUnavailable :exec
-- Only the periods of one academic year's bell schedules (other years keep theirs).
DELETE FROM teacher_unavailable_periods u
WHERE u.tenant_id = @tenant_id AND u.employee_id = @employee_id AND u.period_id IN (
    SELECT p.id FROM periods p JOIN bell_schedules b ON b.id = p.bell_schedule_id
    WHERE b.academic_year_id = @academic_year_id);

-- name: TtInsertUnavailable :exec
INSERT INTO teacher_unavailable_periods (id, tenant_id, employee_id, weekday, period_id)
SELECT unnest(@ids::uuid[]), @tenant_id, @employee_id, unnest(@weekdays::smallint[]), unnest(@period_ids::uuid[]);

-- name: TtBranchEmployee :one
SELECT id, full_name, branch_id FROM employees
WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL AND status IN ('active', 'on_leave');

-- name: TtSectionAssignments :many
-- Who teaches each subject in a section: the primary teacher first.
SELECT subject_id, employee_id FROM teacher_assignments
WHERE tenant_id = @tenant_id AND section_id = @section_id
ORDER BY role = 'primary' DESC, created_at;

-- name: TtSectionRoom :one
SELECT room_id FROM sections WHERE tenant_id = @tenant_id AND id = @id;

-- name: TtYearLoad :many
-- Lessons per teacher and weekday in a branch's published timetables for a year.
SELECT sl.employee_id, sl.weekday, count(*)::int AS lessons
FROM timetable_slots sl
JOIN timetables t ON t.id = sl.timetable_id AND t.status = 'published'
WHERE sl.tenant_id = @tenant_id AND t.branch_id = @branch_id AND t.academic_year_id = @academic_year_id
  AND sl.employee_id IS NOT NULL
GROUP BY sl.employee_id, sl.weekday;
