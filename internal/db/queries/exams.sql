-- M10 exams (2.3). Marks and percentages travel as hundredths (bigint) so Go never does float maths;
-- -1 / uuid.Nil / '' are "no value" sentinels where sqlc would otherwise mistype a nullable expression.

-- ── Setup: grading scales and assessment types ──────────────────────────

-- name: ExSetupCounts :one
SELECT (SELECT count(*) FROM grading_scales g WHERE g.tenant_id = @tenant_id)::int AS scales,
       (SELECT count(*) FROM assessment_types a WHERE a.tenant_id = @tenant_id)::int AS types;

-- name: ExScales :many
SELECT g.id, g.name, g.type, g.is_default, g.updated_at,
       EXISTS (SELECT 1 FROM exams x WHERE x.grading_scale_id = g.id)::bool AS in_use
FROM grading_scales g
WHERE g.tenant_id = @tenant_id
ORDER BY g.is_default DESC, g.name;

-- name: ExBands :many
SELECT b.id, b.grading_scale_id, (b.min_percent * 100)::bigint AS min_x100, (b.max_percent * 100)::bigint AS max_x100,
       b.grade, COALESCE((b.grade_point * 100)::bigint, -1)::bigint AS point_x100,
       COALESCE(b.remark, '')::text AS remark, b.is_fail
FROM grading_scale_bands b
WHERE b.tenant_id = @tenant_id AND b.grading_scale_id = ANY(@scale_ids::uuid[])
ORDER BY b.grading_scale_id, b.min_percent DESC;

-- name: ExInsertScale :exec
INSERT INTO grading_scales (id, tenant_id, name, type, is_default, created_by, updated_by)
VALUES (@id, @tenant_id, @name, @type, @is_default, @user_id, @user_id);

-- name: ExUpdateScale :execrows
UPDATE grading_scales SET name = @name, type = @type, is_default = @is_default, updated_by = @user_id
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ExClearDefaultScale :exec
UPDATE grading_scales SET is_default = false WHERE tenant_id = @tenant_id AND is_default AND id <> @keep_id;

-- name: ExDefaultScale :one
SELECT id FROM grading_scales WHERE tenant_id = @tenant_id AND is_default;

-- name: ExDeleteScale :execrows
DELETE FROM grading_scales WHERE tenant_id = @tenant_id AND id = @id;

-- name: ExDeleteBands :exec
DELETE FROM grading_scale_bands WHERE tenant_id = @tenant_id AND grading_scale_id = @grading_scale_id;

-- name: ExInsertBands :exec
INSERT INTO grading_scale_bands (id, tenant_id, grading_scale_id, min_percent, max_percent, grade, grade_point, remark, is_fail)
SELECT u.id, @tenant_id, @grading_scale_id, u.min_x100::numeric / 100, u.max_x100::numeric / 100, u.grade,
       NULLIF(u.point_x100, -1)::numeric / 100, NULLIF(u.remark, ''), u.is_fail
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@min_x100::bigint[]) AS min_x100, unnest(@max_x100::bigint[]) AS max_x100, unnest(@grades::text[]) AS grade, unnest(@point_x100::bigint[]) AS point_x100, unnest(@remarks::text[]) AS remark, unnest(@is_fail::bool[]) AS is_fail) AS u;

-- name: ExAssessmentTypes :many
SELECT a.id, a.name, a.code, COALESCE((a.default_weight * 100)::bigint, -1)::bigint AS weight_x100, a.updated_at,
       EXISTS (SELECT 1 FROM exams x WHERE x.assessment_type_id = a.id)::bool AS in_use
FROM assessment_types a
WHERE a.tenant_id = @tenant_id
ORDER BY a.name;

-- name: ExInsertAssessmentType :exec
INSERT INTO assessment_types (id, tenant_id, name, code, default_weight)
VALUES (@id, @tenant_id, @name, @code, NULLIF(@weight_x100::bigint, -1)::numeric / 100);

-- name: ExUpdateAssessmentType :execrows
UPDATE assessment_types SET name = @name, code = @code, default_weight = NULLIF(@weight_x100::bigint, -1)::numeric / 100
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ExDeleteAssessmentType :execrows
DELETE FROM assessment_types WHERE tenant_id = @tenant_id AND id = @id;

-- ── Lookups ─────────────────────────────────────────────────────────────

-- name: ExSections :many
SELECT s.id, s.name, c.id AS class_id, c.name AS class_name
FROM sections s JOIN classes c ON c.id = s.class_id AND c.deleted_at IS NULL
WHERE s.tenant_id = @tenant_id AND c.branch_id = @branch_id AND s.academic_year_id = @academic_year_id
ORDER BY c.sort, c.name, s.name;

-- name: ExClassSubjects :many
SELECT cs.class_id, cs.subject_id, sj.name, sj.code, sj.assessment_mode,
       COALESCE((cs.max_marks * 100)::bigint, 10000)::bigint AS max_x100,
       COALESCE((cs.pass_marks * 100)::bigint, -1)::bigint AS pass_x100
FROM class_subjects cs JOIN subjects sj ON sj.id = cs.subject_id AND sj.deleted_at IS NULL
JOIN classes c ON c.id = cs.class_id AND c.deleted_at IS NULL
WHERE cs.tenant_id = @tenant_id AND c.branch_id = @branch_id AND cs.academic_year_id = @academic_year_id
ORDER BY c.sort, cs.sort, sj.name;

-- name: ExTerms :many
SELECT id, name, sequence, start_date, end_date FROM terms
WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id ORDER BY sequence;

-- name: ExStaff :many
SELECT e.id, e.full_name, e.employee_code
FROM employees e
WHERE e.tenant_id = @tenant_id AND e.branch_id = @branch_id AND e.deleted_at IS NULL AND e.status IN ('active', 'on_leave')
ORDER BY e.full_name;

-- name: ExRooms :many
SELECT id, name, code, capacity FROM rooms
WHERE tenant_id = @tenant_id AND branch_id = @branch_id AND deleted_at IS NULL ORDER BY code;

-- name: ExYear :one
SELECT y.id, y.branch_id, y.status, y.start_date, y.end_date FROM academic_years y
WHERE y.tenant_id = @tenant_id AND y.id = @id;

-- ── Exams ───────────────────────────────────────────────────────────────

-- name: ExList :many
SELECT x.id, x.name, x.status, x.start_date, x.end_date, x.term_id, COALESCE(t.name, '')::text AS term_name,
       x.assessment_type_id, a.name AS assessment_type_name, a.code AS assessment_type_code,
       x.grading_scale_id, g.name AS grading_scale_name, x.block_defaulters, x.updated_at, x.marks_due_on,
       x.date_sheet_published_at, x.kind, x.parent_exam_id,
       (SELECT count(*) FROM exam_candidates c2 WHERE c2.exam_id = x.id)::int AS candidates,
       (SELECT count(*) FROM exam_classes ec WHERE ec.exam_id = x.id)::int AS classes,
       (SELECT count(*) FROM exam_papers ep WHERE ep.exam_id = x.id)::int AS papers
FROM exams x
JOIN assessment_types a ON a.id = x.assessment_type_id
JOIN grading_scales g ON g.id = x.grading_scale_id
LEFT JOIN terms t ON t.id = x.term_id
WHERE x.tenant_id = @tenant_id AND x.branch_id = @branch_id AND x.academic_year_id = @academic_year_id
  AND (@status::text = '' OR x.status = @status::text)
ORDER BY x.start_date NULLS LAST, x.name;

-- name: ExGet :one
SELECT x.id, x.branch_id, x.academic_year_id, x.name, x.status, x.start_date, x.end_date, x.term_id,
       COALESCE(t.name, '')::text AS term_name, x.assessment_type_id, a.name AS assessment_type_name,
       a.code AS assessment_type_code, x.grading_scale_id, g.name AS grading_scale_name, x.block_defaulters,
       x.updated_at, x.marks_due_on, y.status AS year_status, y.name AS year_name,
       COALESCE(x.sessions, '[]'::jsonb)::jsonb AS sessions, x.date_sheet_published_at,
       COALESCE(x.seating, '{}'::jsonb)::jsonb AS seating, x.kind, x.parent_exam_id,
       COALESCE(px.name, '')::text AS parent_name,
       (SELECT count(*) FROM exam_candidates xc WHERE xc.exam_id = x.id)::int AS candidates,
       COALESCE(to_char(x.report_issue_date, 'YYYY-MM-DD'), '')::text AS report_issue_date,
       COALESCE(to_char(x.recheck_until, 'YYYY-MM-DD'), '')::text AS recheck_until, x.recheck_fee_minor
FROM exams x
LEFT JOIN exams px ON px.id = x.parent_exam_id
JOIN assessment_types a ON a.id = x.assessment_type_id
JOIN grading_scales g ON g.id = x.grading_scale_id
JOIN academic_years y ON y.id = x.academic_year_id
LEFT JOIN terms t ON t.id = x.term_id
WHERE x.tenant_id = @tenant_id AND x.id = @id;

-- name: ExInsert :exec
INSERT INTO exams (id, tenant_id, branch_id, academic_year_id, term_id, assessment_type_id, name, start_date, end_date,
                   grading_scale_id, block_defaulters, marks_due_on, sessions, kind, parent_exam_id, created_by, updated_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, sqlc.narg(term_id), @assessment_type_id, @name,
        sqlc.narg(start_date), sqlc.narg(end_date), @grading_scale_id, @block_defaulters, sqlc.narg(marks_due_on),
        NULLIF(@sessions::text, '')::jsonb, @kind, sqlc.narg(parent_exam_id), @user_id, @user_id);

-- name: ExUpdate :exec
UPDATE exams SET term_id = sqlc.narg(term_id), assessment_type_id = @assessment_type_id, name = @name,
       start_date = sqlc.narg(start_date), end_date = sqlc.narg(end_date), grading_scale_id = @grading_scale_id,
       block_defaulters = @block_defaulters, marks_due_on = sqlc.narg(marks_due_on),
       sessions = NULLIF(@sessions::text, '')::jsonb, updated_by = @user_id
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ExSetStatus :exec
UPDATE exams SET status = @status, updated_by = @user_id WHERE tenant_id = @tenant_id AND id = @id;

-- name: ExTouch :exec
UPDATE exams SET updated_by = @user_id, updated_at = now() WHERE tenant_id = @tenant_id AND id = @id;

-- name: ExDelete :exec
DELETE FROM exams WHERE tenant_id = @tenant_id AND id = @id;

-- name: ExHasMarks :one
SELECT EXISTS (SELECT 1 FROM marks m JOIN exam_papers p ON p.id = m.exam_paper_id
               WHERE p.tenant_id = @tenant_id AND p.exam_id = @exam_id)::bool;

-- name: ExClasses :many
SELECT ec.class_id, c.name AS class_name
FROM exam_classes ec JOIN classes c ON c.id = ec.class_id
WHERE ec.tenant_id = @tenant_id AND ec.exam_id = @exam_id
ORDER BY c.sort, c.name;

-- name: ExInsertClasses :exec
INSERT INTO exam_classes (id, tenant_id, exam_id, class_id)
SELECT u.id, @tenant_id, @exam_id, u.class_id FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@class_ids::uuid[]) AS class_id) AS u
ON CONFLICT (exam_id, class_id) DO NOTHING;

-- name: ExRemovedClassesWithMarks :many
SELECT DISTINCT p.class_id FROM exam_papers p JOIN marks m ON m.exam_paper_id = p.id
WHERE p.tenant_id = @tenant_id AND p.exam_id = @exam_id AND NOT (p.class_id = ANY(@keep::uuid[]));

-- name: ExDeleteClasses :exec
WITH gone AS (
    DELETE FROM exam_classes ec WHERE ec.tenant_id = @tenant_id AND ec.exam_id = @exam_id
      AND NOT (ec.class_id = ANY(@keep::uuid[]))
)
DELETE FROM exam_papers p WHERE p.tenant_id = @tenant_id AND p.exam_id = @exam_id AND NOT (p.class_id = ANY(@keep::uuid[]));

-- name: ExPapers :many
SELECT p.id, p.class_id, c.name AS class_name, p.subject_id, sj.name AS subject_name, sj.code AS subject_code,
       sj.assessment_mode, p.date, COALESCE(to_char(p.start_time, 'HH24:MI'), '')::text AS start_time,
       COALESCE(to_char(p.end_time, 'HH24:MI'), '')::text AS end_time, p.room_id, COALESCE(r.name, '')::text AS room_name,
       (p.max_marks * 100)::bigint AS max_x100, (p.pass_marks * 100)::bigint AS pass_x100,
       COALESCE(p.components, '[]'::jsonb)::jsonb AS components,
       EXISTS (SELECT 1 FROM marks m WHERE m.exam_paper_id = p.id)::bool AS has_marks
FROM exam_papers p
JOIN classes c ON c.id = p.class_id
JOIN subjects sj ON sj.id = p.subject_id
LEFT JOIN rooms r ON r.id = p.room_id
WHERE p.tenant_id = @tenant_id AND p.exam_id = @exam_id
ORDER BY c.sort, c.name, p.date NULLS LAST, p.start_time NULLS LAST, sj.name;

-- name: ExInvigilators :many
SELECT pi.exam_paper_id, pi.employee_id, e.full_name, pi.room_id
FROM paper_invigilators pi JOIN exam_papers p ON p.id = pi.exam_paper_id JOIN employees e ON e.id = pi.employee_id
WHERE p.tenant_id = @tenant_id AND p.exam_id = @exam_id
ORDER BY e.full_name;

-- name: ExUpsertPapers :exec
INSERT INTO exam_papers (id, tenant_id, exam_id, class_id, subject_id, date, start_time, end_time, room_id,
                         max_marks, pass_marks, components)
SELECT u.id, @tenant_id, @exam_id, u.class_id, u.subject_id, NULLIF(u.date, '')::date, NULLIF(u.start_time, '')::time,
       NULLIF(u.end_time, '')::time, NULLIF(u.room_id, '00000000-0000-0000-0000-000000000000'::uuid),
       u.max_x100::numeric / 100, u.pass_x100::numeric / 100, NULLIF(u.components, '')::jsonb
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@class_ids::uuid[]) AS class_id, unnest(@subject_ids::uuid[]) AS subject_id, unnest(@dates::text[]) AS date, unnest(@start_times::text[]) AS start_time, unnest(@end_times::text[]) AS end_time, unnest(@room_ids::uuid[]) AS room_id, unnest(@max_x100::bigint[]) AS max_x100, unnest(@pass_x100::bigint[]) AS pass_x100, unnest(@components::text[]) AS components) AS u
ON CONFLICT (exam_id, class_id, subject_id) DO UPDATE SET
    date = EXCLUDED.date, start_time = EXCLUDED.start_time, end_time = EXCLUDED.end_time, room_id = EXCLUDED.room_id,
    max_marks = EXCLUDED.max_marks, pass_marks = EXCLUDED.pass_marks, components = EXCLUDED.components, updated_at = now();

-- name: ExDeletePapersExcept :exec
DELETE FROM exam_papers p WHERE p.tenant_id = @tenant_id AND p.exam_id = @exam_id
  AND NOT ((p.class_id, p.subject_id) IN (SELECT unnest(@class_ids::uuid[]), unnest(@subject_ids::uuid[])));

-- name: ExDeleteInvigilators :exec
DELETE FROM paper_invigilators pi USING exam_papers p
WHERE pi.exam_paper_id = p.id AND p.tenant_id = @tenant_id AND p.exam_id = @exam_id;

-- name: ExInsertInvigilators :exec
INSERT INTO paper_invigilators (id, tenant_id, exam_paper_id, employee_id, room_id)
SELECT u.id, @tenant_id, p.id, u.employee_id, NULLIF(u.room_id, '00000000-0000-0000-0000-000000000000'::uuid)
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@class_ids::uuid[]) AS class_id, unnest(@subject_ids::uuid[]) AS subject_id, unnest(@employee_ids::uuid[]) AS employee_id, unnest(@room_ids::uuid[]) AS room_id) AS u
JOIN exam_papers p ON p.exam_id = @exam_id AND p.class_id = u.class_id AND p.subject_id = u.subject_id;

-- name: ExOtherInvigilations :many
-- Invigilation duties of these staff on these dates in other exams (for double-booking checks).
SELECT pi.employee_id, e.full_name, p.date, to_char(p.start_time, 'HH24:MI')::text AS start_time,
       to_char(p.end_time, 'HH24:MI')::text AS end_time, x.name AS exam_name, c.name AS class_name, sj.name AS subject_name
FROM paper_invigilators pi
JOIN exam_papers p ON p.id = pi.exam_paper_id
JOIN exams x ON x.id = p.exam_id
JOIN classes c ON c.id = p.class_id
JOIN subjects sj ON sj.id = p.subject_id
JOIN employees e ON e.id = pi.employee_id
WHERE pi.tenant_id = @tenant_id AND pi.employee_id = ANY(@employee_ids::uuid[]) AND p.exam_id <> @exam_id
  AND p.date = ANY(@dates::date[]) AND p.start_time IS NOT NULL AND p.end_time IS NOT NULL;

-- name: ExStaffByIDs :many
SELECT id FROM employees WHERE tenant_id = @tenant_id AND branch_id = @branch_id AND deleted_at IS NULL
  AND id = ANY(@ids::uuid[]);

-- name: ExRoomsByIDs :many
SELECT id FROM rooms WHERE tenant_id = @tenant_id AND branch_id = @branch_id AND deleted_at IS NULL
  AND id = ANY(@ids::uuid[]);

-- name: ExClassesByIDs :many
SELECT id FROM classes WHERE tenant_id = @tenant_id AND branch_id = @branch_id AND deleted_at IS NULL
  AND id = ANY(@ids::uuid[]);

-- ── Marks ───────────────────────────────────────────────────────────────

-- name: ExPaper :one
SELECT p.id, p.exam_id, p.class_id, c.name AS class_name, p.subject_id, sj.name AS subject_name, sj.assessment_mode,
       p.date, (p.max_marks * 100)::bigint AS max_x100, (p.pass_marks * 100)::bigint AS pass_x100,
       COALESCE(p.components, '[]'::jsonb)::jsonb AS components,
       x.name AS exam_name, x.status AS exam_status, x.branch_id, x.academic_year_id, x.grading_scale_id,
       y.status AS year_status, x.marks_due_on
FROM exam_papers p
JOIN exams x ON x.id = p.exam_id
JOIN classes c ON c.id = p.class_id
JOIN subjects sj ON sj.id = p.subject_id
JOIN academic_years y ON y.id = x.academic_year_id
WHERE p.tenant_id = @tenant_id AND p.id = @id;

-- name: ExSection :one
SELECT s.id, s.name, s.class_id, s.academic_year_id FROM sections s WHERE s.tenant_id = @tenant_id AND s.id = @id;

-- name: ExSheet :one
SELECT ms.id, ms.status, ms.submitted_at, ms.approved_at, COALESCE(ms.returned_reason, '')::text AS returned_reason,
       ms.unlock_requested_at, COALESCE(ms.unlock_reason, '')::text AS unlock_reason,
       COALESCE(ms.unlock_declined, '')::text AS unlock_declined,
       COALESCE((SELECT u.full_name FROM users u WHERE u.id = ms.unlock_requested_by), '')::text AS unlock_requested_by_name,
       COALESCE((SELECT u.full_name FROM users u WHERE u.id = ms.submitted_by), '')::text AS submitted_by_name,
       COALESCE((SELECT u.full_name FROM users u WHERE u.id = ms.approved_by), '')::text AS approved_by_name
FROM mark_sheets ms
WHERE ms.tenant_id = @tenant_id AND ms.exam_paper_id = @exam_paper_id AND ms.section_id = @section_id;

-- name: ExUpsertSheet :exec
INSERT INTO mark_sheets (id, tenant_id, exam_paper_id, section_id, status, submitted_by, submitted_at, approved_by,
                         approved_at, returned_reason)
VALUES (@id, @tenant_id, @exam_paper_id, @section_id, @status, sqlc.narg(submitted_by), sqlc.narg(submitted_at),
        sqlc.narg(approved_by), sqlc.narg(approved_at), sqlc.narg(returned_reason))
ON CONFLICT (exam_paper_id, section_id) DO UPDATE SET
    status = EXCLUDED.status, submitted_by = EXCLUDED.submitted_by, submitted_at = EXCLUDED.submitted_at,
    approved_by = EXCLUDED.approved_by, approved_at = EXCLUDED.approved_at, returned_reason = EXCLUDED.returned_reason,
    unlock_requested_by = NULL, unlock_requested_at = NULL, unlock_reason = NULL,
    unlock_declined = CASE WHEN EXCLUDED.status = mark_sheets.status THEN mark_sheets.unlock_declined END,
    updated_at = now();

-- name: ExRoster :many
-- A section's students who sit a paper: current enrollments (electives only for those who chose them), plus
-- anyone who already has a mark.
SELECT en.id AS enrollment_id, st.id AS student_id, st.full_name, st.admission_no, COALESCE(en.roll_no, '')::text AS roll_no,
       en.status AS enrollment_status,
       COALESCE(m.id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS mark_id,
       COALESCE((m.marks_obtained * 100)::bigint, -1)::bigint AS marks_x100,
       COALESCE(m.component_marks, 'null'::jsonb)::jsonb AS component_marks,
       COALESCE(m.grade, '')::text AS grade, COALESCE(m.is_absent, false)::bool AS is_absent,
       COALESCE(m.is_exempt, false)::bool AS is_exempt, COALESCE(m.remarks, '')::text AS remarks,
       COALESCE(m.absence_reason, '')::text AS absence_reason, COALESCE(m.version, 0)::int AS version
FROM enrollments en
JOIN students st ON st.id = en.student_id AND st.deleted_at IS NULL
JOIN exam_papers p ON p.id = @exam_paper_id
JOIN exams x ON x.id = p.exam_id
LEFT JOIN class_subjects cs ON cs.class_id = p.class_id AND cs.academic_year_id = en.academic_year_id AND cs.subject_id = p.subject_id
LEFT JOIN marks m ON m.exam_paper_id = p.id AND m.enrollment_id = en.id
WHERE en.tenant_id = @tenant_id AND en.section_id = @section_id::uuid AND en.academic_year_id = @academic_year_id
  AND (m.id IS NOT NULL OR (en.status NOT IN ('transferred', 'left') AND (x.parent_exam_id IS NULL OR EXISTS (SELECT 1 FROM exam_candidates xc WHERE xc.exam_id = x.id AND xc.enrollment_id = en.id AND p.subject_id = ANY(xc.subject_ids)))
       AND (cs.id IS NULL OR (NOT cs.is_optional AND cs.elective_group_id IS NULL)
            OR EXISTS (SELECT 1 FROM student_electives se WHERE se.enrollment_id = en.id AND se.class_subject_id = cs.id))))
ORDER BY en.roll_no IS NULL, lpad(en.roll_no, 12, '0'), st.full_name;

-- name: ExUpsertMarks :exec
INSERT INTO marks (id, tenant_id, exam_paper_id, enrollment_id, marks_obtained, component_marks, grade, is_absent,
                   is_exempt, remarks, absence_reason, entered_by)
SELECT u.id, @tenant_id, @exam_paper_id, u.enrollment_id, NULLIF(u.marks_x100, -1)::numeric / 100,
       NULLIF(u.component_marks, '')::jsonb, NULLIF(u.grade, ''), u.is_absent, u.is_exempt, NULLIF(u.remarks, ''),
       NULLIF(u.absence_reason, ''), @user_id
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@enrollment_ids::uuid[]) AS enrollment_id, unnest(@marks_x100::bigint[]) AS marks_x100, unnest(@component_marks::text[]) AS component_marks, unnest(@grades::text[]) AS grade, unnest(@is_absent::bool[]) AS is_absent, unnest(@is_exempt::bool[]) AS is_exempt, unnest(@remarks::text[]) AS remarks, unnest(@absence_reasons::text[]) AS absence_reason) AS u
ON CONFLICT (exam_paper_id, enrollment_id) DO UPDATE SET
    marks_obtained = EXCLUDED.marks_obtained, component_marks = EXCLUDED.component_marks, grade = EXCLUDED.grade,
    is_absent = EXCLUDED.is_absent, is_exempt = EXCLUDED.is_exempt, remarks = EXCLUDED.remarks,
    absence_reason = EXCLUDED.absence_reason, entered_by = EXCLUDED.entered_by, version = marks.version + 1, updated_at = now()
WHERE (marks.marks_obtained, marks.component_marks, marks.grade, marks.is_absent, marks.is_exempt, marks.remarks,
       marks.absence_reason)
      IS DISTINCT FROM
      (EXCLUDED.marks_obtained, EXCLUDED.component_marks, EXCLUDED.grade, EXCLUDED.is_absent, EXCLUDED.is_exempt, EXCLUDED.remarks,
       EXCLUDED.absence_reason);

-- name: ExDeleteMarks :exec
DELETE FROM marks WHERE tenant_id = @tenant_id AND exam_paper_id = @exam_paper_id AND enrollment_id = ANY(@enrollment_ids::uuid[]);

-- name: ExTeaches :one
-- Whether the user is a subject teacher (primary or assistant) of the section for the subject.
SELECT EXISTS (SELECT 1 FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
               WHERE ta.tenant_id = @tenant_id AND ta.section_id = @section_id AND ta.subject_id = @subject_id
                 AND e.user_id = @user_id AND e.deleted_at IS NULL)::bool;

-- name: ExSheets :many
-- Mark sheet progress per paper × section. exam_id = uuid.Nil → every exam of the year in the branch;
-- user_id = uuid.Nil → every section, else only sections the user teaches the subject in.
SELECT x.id AS exam_id, x.name AS exam_name, x.status AS exam_status, p.id AS paper_id, p.class_id, c.name AS class_name,
       p.subject_id, sj.name AS subject_name, p.date, s.id AS section_id, s.name AS section_name,
       COALESCE(ms.status, 'draft')::text AS status, x.marks_due_on, ms.submitted_at,
       (ms.unlock_requested_at IS NOT NULL)::bool AS unlock_requested, COALESCE(ms.unlock_reason, '')::text AS unlock_reason,
       COALESCE((SELECT e.id FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
                 WHERE ta.section_id = s.id AND ta.subject_id = p.subject_id ORDER BY ta.role = 'primary' DESC LIMIT 1),
                '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS teacher_id,
       COALESCE((SELECT e.full_name FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
                 WHERE ta.section_id = s.id AND ta.subject_id = p.subject_id ORDER BY ta.role = 'primary' DESC LIMIT 1), '')::text AS teacher_name,
       (SELECT count(*) FROM enrollments en
        LEFT JOIN class_subjects cs ON cs.class_id = p.class_id AND cs.academic_year_id = en.academic_year_id AND cs.subject_id = p.subject_id
        WHERE en.section_id = s.id AND en.academic_year_id = x.academic_year_id AND en.status NOT IN ('transferred', 'left')
          AND (x.parent_exam_id IS NULL OR EXISTS (SELECT 1 FROM exam_candidates xc WHERE xc.exam_id = x.id AND xc.enrollment_id = en.id AND p.subject_id = ANY(xc.subject_ids)))
          AND (cs.id IS NULL OR (NOT cs.is_optional AND cs.elective_group_id IS NULL)
               OR EXISTS (SELECT 1 FROM student_electives se WHERE se.enrollment_id = en.id AND se.class_subject_id = cs.id)))::int AS students,
       (SELECT count(*) FROM marks m JOIN enrollments en ON en.id = m.enrollment_id
        WHERE m.exam_paper_id = p.id AND en.section_id = s.id)::int AS entered
FROM exam_papers p
JOIN exams x ON x.id = p.exam_id
JOIN classes c ON c.id = p.class_id
JOIN subjects sj ON sj.id = p.subject_id
JOIN sections s ON s.class_id = p.class_id AND s.academic_year_id = x.academic_year_id
LEFT JOIN mark_sheets ms ON ms.exam_paper_id = p.id AND ms.section_id = s.id
WHERE p.tenant_id = @tenant_id AND x.branch_id = @branch_id AND x.academic_year_id = @academic_year_id
  AND (@exam_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR x.id = @exam_id::uuid)
  AND (x.parent_exam_id IS NULL OR EXISTS (SELECT 1 FROM exam_candidates xc JOIN enrollments en2 ON en2.id = xc.enrollment_id
       WHERE xc.exam_id = x.id AND en2.section_id = s.id AND p.subject_id = ANY(xc.subject_ids)))
  AND (@user_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR EXISTS (
        SELECT 1 FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
        WHERE ta.section_id = s.id AND ta.subject_id = p.subject_id AND e.user_id = @user_id::uuid AND e.deleted_at IS NULL))
ORDER BY x.start_date NULLS LAST, x.name, c.sort, c.name, p.date NULLS LAST, sj.name, s.name;

-- name: ExSubmittedSheets :many
SELECT ms.id FROM mark_sheets ms JOIN exam_papers p ON p.id = ms.exam_paper_id
WHERE ms.tenant_id = @tenant_id AND p.exam_id = @exam_id AND ms.status = 'submitted';

-- name: ExApproveSheets :exec
UPDATE mark_sheets SET status = 'approved', approved_by = @user_id, approved_at = now(), returned_reason = NULL
WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]);

-- ── Mark entry controls (E2, D095) ─────────────────────────────────────

-- name: ExRequestUnlock :execrows
UPDATE mark_sheets SET unlock_requested_by = @user_id, unlock_requested_at = now(), unlock_reason = @reason,
       unlock_declined = NULL
WHERE tenant_id = @tenant_id AND exam_paper_id = @exam_paper_id AND section_id = @section_id
  AND status IN ('submitted', 'approved');

-- name: ExDeclineUnlock :execrows
UPDATE mark_sheets SET unlock_requested_by = NULL, unlock_requested_at = NULL, unlock_reason = NULL,
       unlock_declined = @note
WHERE tenant_id = @tenant_id AND exam_paper_id = @exam_paper_id AND section_id = @section_id
  AND unlock_requested_at IS NOT NULL;

-- name: ExReminderTargets :many
-- Teachers (with a login) of the incomplete sheets of exams that accept marks. exam_id = Nil → every such exam
-- of the tenant whose deadline is on or before remind_until (the daily job); otherwise one exam.
SELECT x.id AS exam_id, x.name AS exam_name, x.marks_due_on, p.id AS paper_id, c.name AS class_name, sj.name AS subject_name,
       s.id AS section_id, s.name AS section_name, u.id AS user_id, u.full_name, COALESCE(u.email, '')::text AS email
FROM exam_papers p
JOIN exams x ON x.id = p.exam_id AND x.status IN ('ongoing', 'marks_entry')
JOIN academic_years y ON y.id = x.academic_year_id AND y.status <> 'closed'
JOIN classes c ON c.id = p.class_id
JOIN subjects sj ON sj.id = p.subject_id
JOIN sections s ON s.class_id = p.class_id AND s.academic_year_id = x.academic_year_id
JOIN teacher_assignments ta ON ta.section_id = s.id AND ta.subject_id = p.subject_id
JOIN employees e ON e.id = ta.employee_id AND e.deleted_at IS NULL AND e.user_id IS NOT NULL
JOIN users u ON u.id = e.user_id
LEFT JOIN mark_sheets ms ON ms.exam_paper_id = p.id AND ms.section_id = s.id
WHERE p.tenant_id = @tenant_id AND COALESCE(ms.status, 'draft') = 'draft'
  AND (x.parent_exam_id IS NULL OR EXISTS (SELECT 1 FROM exam_candidates xc JOIN enrollments en2 ON en2.id = xc.enrollment_id
       WHERE xc.exam_id = x.id AND en2.section_id = s.id AND p.subject_id = ANY(xc.subject_ids)))
  AND (CASE WHEN @exam_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid
            THEN x.marks_due_on IS NOT NULL AND x.marks_due_on <= @remind_until::date
            ELSE x.id = @exam_id::uuid END)
ORDER BY u.id, x.name, c.name, sj.name, s.name;

-- name: ExLiveTenants :many
-- Schools the daily marks reminder visits (each is then read under its own tenant, so RLS applies).
SELECT id, timezone FROM tenants WHERE deleted_at IS NULL AND status IN ('trial', 'active', 'past_due');

-- name: ExModerationMarks :many
-- The marks a moderation can change: sat (not absent/exempt) and with a mark, optionally one section.
SELECT m.id, (m.marks_obtained * 100)::bigint AS marks_x100, COALESCE(m.component_marks, 'null'::jsonb)::jsonb AS component_marks
FROM marks m JOIN enrollments en ON en.id = m.enrollment_id
WHERE m.tenant_id = @tenant_id AND m.exam_paper_id = @exam_paper_id AND NOT m.is_absent AND NOT m.is_exempt
  AND m.marks_obtained IS NOT NULL
  AND (@section_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR en.section_id = @section_id::uuid);

-- name: ExSetModeratedMarks :exec
UPDATE marks m SET marks_obtained = u.marks_x100::numeric / 100, component_marks = NULLIF(u.component_marks, '')::jsonb,
       version = m.version + 1, updated_at = now()
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@marks_x100::bigint[]) AS marks_x100,
             unnest(@component_marks::text[]) AS component_marks) AS u
WHERE m.tenant_id = @tenant_id AND m.id = u.id;

-- name: ExInsertModeration :exec
INSERT INTO paper_moderations (id, tenant_id, exam_paper_id, section_id, component, method, value, cap, only_below,
                               reason, affected, previous, applied_by)
VALUES (@id, @tenant_id, @exam_paper_id, sqlc.narg(section_id), sqlc.narg(component), @method,
        (@value_x10000::bigint)::numeric / 10000, (sqlc.narg(cap_x100)::bigint)::numeric / 100,
        (sqlc.narg(only_below_x100)::bigint)::numeric / 100, @reason, @affected, @previous, @user_id);

-- name: ExModerations :many
SELECT pm.id, pm.section_id, COALESCE(s.name, '')::text AS section_name, COALESCE(pm.component, '')::text AS component,
       pm.method, (pm.value * 10000)::bigint AS value_x10000, COALESCE((pm.cap * 100)::bigint, -1)::bigint AS cap_x100,
       COALESCE((pm.only_below * 100)::bigint, -1)::bigint AS only_below_x100, pm.reason, pm.affected, pm.undone_at, pm.created_at,
       COALESCE((SELECT u.full_name FROM users u WHERE u.id = pm.applied_by), '')::text AS applied_by_name
FROM paper_moderations pm LEFT JOIN sections s ON s.id = pm.section_id
WHERE pm.tenant_id = @tenant_id AND pm.exam_paper_id = @exam_paper_id
ORDER BY pm.created_at DESC;

-- name: ExLastModeration :one
SELECT pm.id, pm.previous FROM paper_moderations pm
WHERE pm.tenant_id = @tenant_id AND pm.exam_paper_id = @exam_paper_id AND pm.undone_at IS NULL
ORDER BY pm.created_at DESC LIMIT 1;

-- name: ExUndoModeration :exec
UPDATE paper_moderations SET undone_at = now() WHERE tenant_id = @tenant_id AND id = @id;

-- name: ExTenantTimezone :one
SELECT timezone FROM tenants WHERE id = @id;

-- ── Date sheet publishing, seating and invigilation (E3) ─────────────────

-- name: ExMarkDateSheetPublished :execrows
UPDATE exams SET date_sheet_published_at = now()
WHERE tenant_id = @tenant_id AND id = @id AND date_sheet_published_at IS NULL;

-- name: ExExamStudents :many
-- Everyone sitting the exam: current enrollments in its classes (in class, section and roll order).
SELECT en.id AS enrollment_id, st.id AS student_id, st.full_name, st.admission_no, COALESCE(en.roll_no, '')::text AS roll_no,
       en.class_id, c.name AS class_name, COALESCE(en.section_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS section_id,
       COALESCE(sc.name, '')::text AS section_name
FROM exams x
JOIN exam_classes ec ON ec.exam_id = x.id
JOIN enrollments en ON en.class_id = ec.class_id AND en.academic_year_id = x.academic_year_id
JOIN students st ON st.id = en.student_id AND st.deleted_at IS NULL
JOIN classes c ON c.id = en.class_id
LEFT JOIN sections sc ON sc.id = en.section_id
WHERE x.tenant_id = @tenant_id AND x.id = @exam_id AND en.status NOT IN ('transferred', 'left', 'graduated')
  AND (x.parent_exam_id IS NULL OR EXISTS (SELECT 1 FROM exam_candidates xc WHERE xc.exam_id = x.id AND xc.enrollment_id = en.id))
ORDER BY c.sort, c.name, sc.name NULLS LAST, en.roll_no IS NULL, lpad(en.roll_no, 12, '0'), st.full_name;

-- name: ExSeatingRooms :many
SELECT sr.id, sr.room_id, r.name AS room_name, r.code AS room_code, r.capacity, sr.rows, sr.cols, sr.position
FROM exam_seating_rooms sr JOIN rooms r ON r.id = sr.room_id
WHERE sr.tenant_id = @tenant_id AND sr.exam_id = @exam_id
ORDER BY sr.position, r.code;

-- name: ExDeleteSeatingRooms :exec
DELETE FROM exam_seating_rooms WHERE tenant_id = @tenant_id AND exam_id = @exam_id;

-- name: ExInsertSeatingRooms :exec
INSERT INTO exam_seating_rooms (id, tenant_id, exam_id, room_id, rows, cols, position)
SELECT u.id, @tenant_id, @exam_id, u.room_id, u.rows, u.cols, u.position
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@room_ids::uuid[]) AS room_id, unnest(@rows::int[]) AS rows,
             unnest(@cols::int[]) AS cols, unnest(@positions::int[]) AS position) AS u;

-- name: ExDeleteSeats :exec
DELETE FROM exam_seats WHERE tenant_id = @tenant_id AND exam_id = @exam_id;

-- name: ExInsertSeats :exec
INSERT INTO exam_seats (id, tenant_id, exam_id, seating_room_id, enrollment_id, seat_no, row_no, col_no)
SELECT u.id, @tenant_id, @exam_id, u.seating_room_id, u.enrollment_id, u.seat_no, u.row_no, u.col_no
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@seating_room_ids::uuid[]) AS seating_room_id,
             unnest(@enrollment_ids::uuid[]) AS enrollment_id, unnest(@seat_nos::int[]) AS seat_no,
             unnest(@row_nos::int[]) AS row_no, unnest(@col_nos::int[]) AS col_no) AS u;

-- name: ExSeats :many
SELECT s.seating_room_id, s.enrollment_id, s.seat_no, s.row_no, s.col_no
FROM exam_seats s WHERE s.tenant_id = @tenant_id AND s.exam_id = @exam_id
ORDER BY s.seating_room_id, s.seat_no;

-- name: ExSetSeating :exec
UPDATE exams SET seating = NULLIF(@seating::text, '')::jsonb, updated_by = @user_id
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ExOtherRoomPapers :many
-- Papers of other exams in these rooms on these dates (a room can't hold two exams at once).
SELECT p.room_id, p.date, to_char(p.start_time, 'HH24:MI')::text AS start_time, to_char(p.end_time, 'HH24:MI')::text AS end_time,
       x.name AS exam_name, c.name AS class_name, sj.name AS subject_name
FROM exam_papers p
JOIN exams x ON x.id = p.exam_id
JOIN classes c ON c.id = p.class_id
JOIN subjects sj ON sj.id = p.subject_id
WHERE p.tenant_id = @tenant_id AND p.exam_id <> @exam_id AND p.room_id = ANY(@room_ids::uuid[])
  AND p.date = ANY(@dates::date[]) AND p.start_time IS NOT NULL AND p.end_time IS NOT NULL;

-- name: ExStudentExamPapers :many
-- A child's papers in exams whose date sheet is out (not draft), with their seat; electives only when chosen.
SELECT x.id AS exam_id, x.name AS exam_name, x.status AS exam_status, x.start_date, x.end_date,
       p.id AS paper_id, sj.name AS subject_name, p.date, COALESCE(to_char(p.start_time, 'HH24:MI'), '')::text AS start_time,
       COALESCE(to_char(p.end_time, 'HH24:MI'), '')::text AS end_time,
       COALESCE(sr_room.name, r.name, '')::text AS room_name, COALESCE(seat.seat_no, 0)::int AS seat_no,
       c.name AS class_name
FROM enrollments en
JOIN exams x ON x.academic_year_id = en.academic_year_id AND x.status <> 'draft'
JOIN exam_classes ec ON ec.exam_id = x.id AND ec.class_id = en.class_id
JOIN exam_papers p ON p.exam_id = x.id AND p.class_id = en.class_id
JOIN subjects sj ON sj.id = p.subject_id
JOIN classes c ON c.id = en.class_id
LEFT JOIN rooms r ON r.id = p.room_id
LEFT JOIN exam_seats seat ON seat.exam_id = x.id AND seat.enrollment_id = en.id
LEFT JOIN exam_seating_rooms sr ON sr.id = seat.seating_room_id
LEFT JOIN rooms sr_room ON sr_room.id = sr.room_id
LEFT JOIN class_subjects cs ON cs.class_id = p.class_id AND cs.academic_year_id = en.academic_year_id AND cs.subject_id = p.subject_id
WHERE en.tenant_id = @tenant_id AND en.student_id = @student_id AND en.status NOT IN ('transferred', 'left')
  AND (x.parent_exam_id IS NULL OR EXISTS (SELECT 1 FROM exam_candidates xc WHERE xc.exam_id = x.id AND xc.enrollment_id = en.id AND p.subject_id = ANY(xc.subject_ids)))
  AND (cs.id IS NULL OR (NOT cs.is_optional AND cs.elective_group_id IS NULL)
       OR EXISTS (SELECT 1 FROM student_electives se WHERE se.enrollment_id = en.id AND se.class_subject_id = cs.id))
ORDER BY x.start_date DESC NULLS LAST, x.id, p.date NULLS LAST, p.start_time NULLS LAST, sj.name;

-- ── Admit cards (E4, D097) ──

-- name: ExAdmitStudents :many
-- Students sitting the exam with what their admit card prints: photo, guardian, seat and the card's code.
SELECT en.id AS enrollment_id, st.id AS student_id, st.full_name, st.admission_no,
       COALESCE(en.roll_no, '')::text AS roll_no, st.dob, en.class_id, c.name AS class_name,
       COALESCE(en.section_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS section_id,
       COALESCE(sc.name, '')::text AS section_name, COALESCE(f.bucket_key, '')::text AS photo_key,
       COALESCE(g.full_name, '')::text AS guardian_name, COALESCE(seat.seat_no, 0)::int AS seat_no,
       COALESCE(rm.name, '')::text AS seat_room, COALESCE(ac.code, '')::text AS code, ac.released_at,
       COALESCE(ac.released_reason, '')::text AS released_reason,
       COALESCE((SELECT xc.subject_ids FROM exam_candidates xc WHERE xc.exam_id = x.id AND xc.enrollment_id = en.id),
                '{}'::uuid[])::uuid[] AS candidate_subjects
FROM exams x
JOIN exam_classes ec ON ec.exam_id = x.id
JOIN enrollments en ON en.class_id = ec.class_id AND en.academic_year_id = x.academic_year_id
JOIN students st ON st.id = en.student_id AND st.deleted_at IS NULL
JOIN classes c ON c.id = en.class_id
LEFT JOIN sections sc ON sc.id = en.section_id
LEFT JOIN files f ON f.id = st.photo_file_id AND f.deleted_at IS NULL
LEFT JOIN LATERAL (
    SELECT gu.full_name FROM student_guardians sg JOIN guardians gu ON gu.id = sg.guardian_id
    WHERE sg.student_id = st.id
    ORDER BY sg.is_primary_contact DESC, sg.is_fee_payer DESC, sg.created_at
    LIMIT 1
) g ON true
LEFT JOIN exam_seats seat ON seat.exam_id = x.id AND seat.enrollment_id = en.id
LEFT JOIN exam_seating_rooms sr ON sr.id = seat.seating_room_id
LEFT JOIN rooms rm ON rm.id = sr.room_id
LEFT JOIN admit_cards ac ON ac.exam_id = x.id AND ac.enrollment_id = en.id
WHERE x.tenant_id = @tenant_id AND x.id = @exam_id AND en.status NOT IN ('transferred', 'left', 'graduated')
  AND (x.parent_exam_id IS NULL OR EXISTS (SELECT 1 FROM exam_candidates xc WHERE xc.exam_id = x.id AND xc.enrollment_id = en.id))
  AND (sqlc.narg(class_id)::uuid IS NULL OR en.class_id = sqlc.narg(class_id)::uuid)
  AND (sqlc.narg(section_id)::uuid IS NULL OR en.section_id = sqlc.narg(section_id)::uuid)
  AND (sqlc.narg(student_id)::uuid IS NULL OR st.id = sqlc.narg(student_id)::uuid)
ORDER BY c.sort, c.name, sc.name NULLS LAST, en.roll_no IS NULL, lpad(en.roll_no, 12, '0'), st.full_name;

-- name: ExAdmitEnsure :exec
-- Gives every listed enrollment a card (and its code) if it has none yet.
INSERT INTO admit_cards (id, tenant_id, exam_id, enrollment_id, code)
SELECT u.id, @tenant_id, @exam_id, u.enrollment_id, u.code
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@enrollment_ids::uuid[]) AS enrollment_id,
             unnest(@codes::text[]) AS code) AS u
ON CONFLICT DO NOTHING;

-- name: ExAdmitRelease :execrows
UPDATE admit_cards SET released_at = now(), released_by = @user_id, released_reason = @reason
WHERE tenant_id = @tenant_id AND exam_id = @exam_id AND enrollment_id = ANY(@enrollment_ids::uuid[]);

-- name: ExAdmitUnrelease :execrows
UPDATE admit_cards SET released_at = NULL, released_by = NULL, released_reason = NULL
WHERE tenant_id = @tenant_id AND exam_id = @exam_id AND enrollment_id = ANY(@enrollment_ids::uuid[]);

-- name: ExSetAdmitInstructions :exec
UPDATE exams SET admit_instructions = @instructions, updated_by = @user_id WHERE tenant_id = @tenant_id AND id = @id;

-- name: ExAdmitInstructions :one
SELECT admit_instructions FROM exams WHERE tenant_id = @tenant_id AND id = @id;

-- name: ExAdmitPapers :many
-- The exam's dated papers per class, for the card's timetable.
SELECT p.class_id, p.subject_id, sj.name AS subject_name, p.date, COALESCE(to_char(p.start_time, 'HH24:MI'), '')::text AS start_time,
       COALESCE(to_char(p.end_time, 'HH24:MI'), '')::text AS end_time, COALESCE(r.name, '')::text AS room_name
FROM exam_papers p
JOIN subjects sj ON sj.id = p.subject_id
LEFT JOIN rooms r ON r.id = p.room_id
WHERE p.tenant_id = @tenant_id AND p.exam_id = @exam_id
ORDER BY p.class_id, p.date NULLS LAST, p.start_time NULLS LAST, sj.name;

-- name: ExPublicTenant :one
-- Admit card verification: the school by slug (tenants has no RLS).
SELECT id, name FROM tenants WHERE slug = @slug AND deleted_at IS NULL;

-- name: ExTenantSlug :one
SELECT slug::text AS slug FROM tenants WHERE id = @id;

-- name: ExAdmitVerify :one
SELECT st.full_name, COALESCE(en.roll_no, '')::text AS roll_no, c.name AS class_name, COALESCE(sc.name, '')::text AS section_name,
       x.name AS exam_name, x.start_date, x.end_date, b.name AS branch_name, COALESCE(seat.seat_no, 0)::int AS seat_no,
       COALESCE(rm.name, '')::text AS seat_room
FROM admit_cards ac
JOIN exams x ON x.id = ac.exam_id
JOIN branches b ON b.id = x.branch_id
JOIN enrollments en ON en.id = ac.enrollment_id
JOIN students st ON st.id = en.student_id
JOIN classes c ON c.id = en.class_id
LEFT JOIN sections sc ON sc.id = en.section_id
LEFT JOIN exam_seats seat ON seat.exam_id = x.id AND seat.enrollment_id = en.id
LEFT JOIN exam_seating_rooms sr ON sr.id = seat.seating_room_id
LEFT JOIN rooms rm ON rm.id = sr.room_id
WHERE ac.tenant_id = @tenant_id AND ac.code = @code AND x.status <> 'draft';

-- ── Supplementary and improvement exams (E5, D098) ──

-- name: ExCandidates :many
SELECT xc.enrollment_id, xc.subject_ids, xc.source, st.id AS student_id, st.full_name, st.admission_no,
       COALESCE(en.roll_no, '')::text AS roll_no, en.class_id, c.name AS class_name,
       COALESCE(sc.name, '')::text AS section_name
FROM exam_candidates xc
JOIN enrollments en ON en.id = xc.enrollment_id
JOIN students st ON st.id = en.student_id
JOIN classes c ON c.id = en.class_id
LEFT JOIN sections sc ON sc.id = en.section_id
WHERE xc.tenant_id = @tenant_id AND xc.exam_id = @exam_id
ORDER BY c.sort, c.name, sc.name NULLS LAST, en.roll_no IS NULL, lpad(en.roll_no, 12, '0'), st.full_name;

-- name: ExDeleteCandidates :exec
DELETE FROM exam_candidates WHERE tenant_id = @tenant_id AND exam_id = @exam_id;

-- name: ExInsertCandidates :exec
INSERT INTO exam_candidates (id, tenant_id, exam_id, enrollment_id, subject_ids, source)
SELECT u.id, @tenant_id, @exam_id, u.enrollment_id, string_to_array(u.subjects, ',')::uuid[], u.source
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@enrollment_ids::uuid[]) AS enrollment_id,
             unnest(@subjects::text[]) AS subjects, unnest(@sources::text[]) AS source) AS u;

-- name: ExParentResults :many
-- A parent exam's results with each student's failed subjects (the pool for supplementary/improvement candidates).
SELECT r.enrollment_id, r.result, (r.percentage * 100)::bigint AS pct_x100, en.class_id, c.name AS class_name,
       COALESCE(sc.name, '')::text AS section_name, st.full_name, st.admission_no, COALESCE(en.roll_no, '')::text AS roll_no,
       COALESCE(array_agg(rs.subject_id) FILTER (WHERE rs.is_pass = false), '{}')::uuid[] AS failed_subjects
FROM results r
JOIN enrollments en ON en.id = r.enrollment_id
JOIN students st ON st.id = en.student_id
JOIN classes c ON c.id = en.class_id
LEFT JOIN sections sc ON sc.id = en.section_id
LEFT JOIN result_subjects rs ON rs.result_id = r.id
WHERE r.tenant_id = @tenant_id AND r.exam_id = @exam_id AND en.status NOT IN ('transferred', 'left')
GROUP BY r.id, r.enrollment_id, r.result, r.percentage, en.class_id, c.name, c.sort, sc.name, st.full_name, st.admission_no, en.roll_no
ORDER BY c.sort, c.name, sc.name NULLS LAST, en.roll_no IS NULL, lpad(en.roll_no, 12, '0'), st.full_name;

-- name: ExEnrollmentsOfClasses :many
-- Current enrollments of an exam's classes (improvement opt-ins must be among them).
SELECT en.id, en.class_id FROM exams x
JOIN exam_classes ec ON ec.exam_id = x.id
JOIN enrollments en ON en.class_id = ec.class_id AND en.academic_year_id = x.academic_year_id
WHERE x.tenant_id = @tenant_id AND x.id = @exam_id AND en.status NOT IN ('transferred', 'left', 'graduated');

-- name: ExParentPaperSubjects :many
SELECT p.class_id, p.subject_id, (p.max_marks * 100)::bigint AS max_x100, (p.pass_marks * 100)::bigint AS pass_x100,
       COALESCE(p.components, 'null'::jsonb)::jsonb AS components
FROM exam_papers p WHERE p.tenant_id = @tenant_id AND p.exam_id = @exam_id;

-- name: ExChildExams :many
SELECT id, name, kind, status FROM exams WHERE tenant_id = @tenant_id AND parent_exam_id = @exam_id ORDER BY created_at;

-- name: ExLatestSupplementary :many
-- The newest computed supplementary/improvement result per enrollment (the final status after a re-exam).
SELECT DISTINCT ON (r.enrollment_id) r.enrollment_id, r.result, (r.percentage * 100)::bigint AS pct_x100, x.name AS exam_name
FROM results r
JOIN exams x ON x.id = r.exam_id AND x.parent_exam_id IS NOT NULL
WHERE r.tenant_id = @tenant_id AND r.enrollment_id = ANY(@enrollment_ids::uuid[]) AND x.status IN ('computed', 'published', 'locked')
ORDER BY r.enrollment_id, x.end_date DESC NULLS LAST, r.created_at DESC;
