-- M10 results (2.4, D036). Sentinels: uuid.Nil for "none", -1 for null numbers, '' for null text.

-- ── Computing an exam ──────────────────────────────────────────────────

-- name: ResCandidates :many
-- Every (paper, student) pair of an exam: students of the paper's class who take the subject (electives only if
-- chosen; transferred/left students only when they already have a mark), with their mark if any.
SELECT p.id AS paper_id, p.subject_id, en.id AS enrollment_id, en.student_id, en.class_id,
       COALESCE(en.section_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS section_id,
       (m.id IS NOT NULL)::bool AS has_mark,
       COALESCE((m.marks_obtained * 100)::bigint, -1)::bigint AS marks_x100,
       COALESCE(m.grade, '')::text AS grade, COALESCE(m.is_absent, false)::bool AS is_absent,
       COALESCE(m.is_exempt, false)::bool AS is_exempt, COALESCE(m.absence_reason, '')::text AS absence_reason,
       sub.name AS subject_name
FROM exam_papers p
JOIN subjects sub ON sub.id = p.subject_id
JOIN exams x ON x.id = p.exam_id
JOIN enrollments en ON en.class_id = p.class_id AND en.academic_year_id = x.academic_year_id
JOIN students st ON st.id = en.student_id AND st.deleted_at IS NULL
LEFT JOIN class_subjects cs ON cs.class_id = p.class_id AND cs.academic_year_id = en.academic_year_id AND cs.subject_id = p.subject_id
LEFT JOIN marks m ON m.exam_paper_id = p.id AND m.enrollment_id = en.id
WHERE p.tenant_id = @tenant_id AND p.exam_id = @exam_id
  AND (m.id IS NOT NULL OR (en.status NOT IN ('transferred', 'left') AND (x.parent_exam_id IS NULL OR EXISTS (SELECT 1 FROM exam_candidates xc WHERE xc.exam_id = x.id AND xc.enrollment_id = en.id AND p.subject_id = ANY(xc.subject_ids)))
       AND (cs.id IS NULL OR (NOT cs.is_optional AND cs.elective_group_id IS NULL)
            OR EXISTS (SELECT 1 FROM student_electives se WHERE se.enrollment_id = en.id AND se.class_subject_id = cs.id))));

-- name: ResSheetStatuses :many
SELECT ms.exam_paper_id, ms.section_id, ms.status
FROM mark_sheets ms JOIN exam_papers p ON p.id = ms.exam_paper_id
WHERE ms.tenant_id = @tenant_id AND p.exam_id = @exam_id;

-- name: ResAttendance :many
-- Daily-register attendance between two dates: present/late count a day, half days half; leave and excused
-- days don't count either way.
SELECT r.student_id,
       sum(CASE WHEN r.status IN ('present', 'late') THEN 100 WHEN r.status = 'half_day' THEN 50 ELSE 0 END)::bigint AS present_x100,
       count(*) FILTER (WHERE r.status NOT IN ('leave', 'excused'))::bigint AS days
FROM attendance_records r
JOIN attendance_sessions s ON s.id = r.session_id AND s.period_id IS NULL
WHERE r.tenant_id = @tenant_id AND r.student_id = ANY(@student_ids::uuid[]) AND r.date BETWEEN @from_date AND @to_date
GROUP BY r.student_id;

-- name: ResTerm :one
SELECT t.start_date, t.end_date FROM terms t WHERE t.tenant_id = @tenant_id AND t.id = @id;

-- name: ResExisting :many
SELECT r.id, r.enrollment_id FROM results r
WHERE r.tenant_id = @tenant_id
  AND (r.exam_id = @exam_id::uuid OR r.aggregation_id = @aggregation_id::uuid);

-- name: ResUpsert :exec
-- Saves computed results; remarks and publication survive a recompute.
INSERT INTO results (id, tenant_id, exam_id, aggregation_id, enrollment_id, class_id, section_id, total_obtained, total_max,
                     percentage, grade, gpa, result, failed_subjects, section_rank, class_rank, attendance_percent,
                     grace_total, outcome_note, rule_set_id)
SELECT u.id, @tenant_id, NULLIF(@exam_id::uuid, '00000000-0000-0000-0000-000000000000'::uuid),
       NULLIF(@aggregation_id::uuid, '00000000-0000-0000-0000-000000000000'::uuid), u.enrollment_id, u.class_id,
       NULLIF(u.section_id, '00000000-0000-0000-0000-000000000000'::uuid), u.obtained::numeric / 100, u.max::numeric / 100,
       u.pct::numeric / 100, NULLIF(u.grade, ''), NULLIF(u.gpa, -1)::numeric / 100, u.result, u.failed,
       NULLIF(u.section_rank, 0), NULLIF(u.class_rank, 0), NULLIF(u.attendance, -1)::numeric / 100,
       u.grace::numeric / 100, u.note, NULLIF(u.rule_set_id, '00000000-0000-0000-0000-000000000000'::uuid)
FROM (SELECT unnest(@grace::bigint[]) AS grace, unnest(@notes::text[]) AS note, unnest(@rule_set_ids::uuid[]) AS rule_set_id, unnest(@ids::uuid[]) AS id, unnest(@enrollment_ids::uuid[]) AS enrollment_id, unnest(@class_ids::uuid[]) AS class_id, unnest(@section_ids::uuid[]) AS section_id, unnest(@obtained::bigint[]) AS obtained, unnest(@max::bigint[]) AS max, unnest(@pct::bigint[]) AS pct, unnest(@grades::text[]) AS grade, unnest(@gpa::bigint[]) AS gpa, unnest(@results::text[]) AS result, unnest(@failed::int[]) AS failed, unnest(@section_ranks::int[]) AS section_rank, unnest(@class_ranks::int[]) AS class_rank, unnest(@attendance::bigint[]) AS attendance) AS u
ON CONFLICT (id) DO UPDATE SET
    class_id = EXCLUDED.class_id, section_id = EXCLUDED.section_id, total_obtained = EXCLUDED.total_obtained,
    total_max = EXCLUDED.total_max, percentage = EXCLUDED.percentage, grade = EXCLUDED.grade, gpa = EXCLUDED.gpa,
    result = EXCLUDED.result, failed_subjects = EXCLUDED.failed_subjects, section_rank = EXCLUDED.section_rank,
    class_rank = EXCLUDED.class_rank, attendance_percent = EXCLUDED.attendance_percent,
    grace_total = EXCLUDED.grace_total, outcome_note = EXCLUDED.outcome_note, rule_set_id = EXCLUDED.rule_set_id,
    updated_at = now();

-- name: ResDeleteExcept :exec
DELETE FROM results r
WHERE r.tenant_id = @tenant_id AND (r.exam_id = @exam_id::uuid OR r.aggregation_id = @aggregation_id::uuid)
  AND NOT (r.id = ANY(@keep::uuid[]));

-- name: ResDeleteSubjects :exec
DELETE FROM result_subjects WHERE tenant_id = @tenant_id AND result_id = ANY(@result_ids::uuid[]);

-- name: ResInsertSubjects :exec
INSERT INTO result_subjects (id, tenant_id, result_id, subject_id, mode, obtained, max, pass_marks, percentage, grade,
                             grade_point, is_pass, status, grace)
SELECT u.id, @tenant_id, u.result_id, u.subject_id, u.mode, NULLIF(u.obtained, -1)::numeric / 100,
       NULLIF(u.max, -1)::numeric / 100, NULLIF(u.pass, -1)::numeric / 100, NULLIF(u.pct, -1)::numeric / 100,
       NULLIF(u.grade, ''), NULLIF(u.point, -1)::numeric / 100, u.is_pass, u.status, u.grace::numeric / 100
FROM (SELECT unnest(@grace::bigint[]) AS grace, unnest(@ids::uuid[]) AS id, unnest(@result_ids::uuid[]) AS result_id, unnest(@subject_ids::uuid[]) AS subject_id, unnest(@modes::text[]) AS mode, unnest(@obtained::bigint[]) AS obtained, unnest(@max::bigint[]) AS max, unnest(@pass::bigint[]) AS pass, unnest(@pct::bigint[]) AS pct, unnest(@grades::text[]) AS grade, unnest(@points::bigint[]) AS point, unnest(@is_pass::bool[]) AS is_pass, unnest(@statuses::text[]) AS status) AS u;

-- name: ResSetExamState :exec
UPDATE exams SET status = @status, computed_at = sqlc.narg(computed_at), published_at = sqlc.narg(published_at),
                 updated_by = @user_id
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ResPublish :exec
UPDATE results SET published_at = sqlc.narg(published_at)
WHERE tenant_id = @tenant_id AND (exam_id = @exam_id::uuid OR aggregation_id = @aggregation_id::uuid);

-- ── Reading results ────────────────────────────────────────────────────

-- name: ResList :many
SELECT r.id, r.enrollment_id, st.id AS student_id, st.full_name, st.admission_no, COALESCE(en.roll_no, '')::text AS roll_no,
       r.class_id, c.name AS class_name,
       COALESCE(r.section_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS section_id,
       COALESCE(s.name, '')::text AS section_name,
       (r.total_obtained * 100)::bigint AS obtained_x100, (r.total_max * 100)::bigint AS max_x100,
       (r.percentage * 100)::bigint AS pct_x100, COALESCE(r.grade, '')::text AS grade,
       COALESCE((r.gpa * 100)::bigint, -1)::bigint AS gpa_x100, r.result, r.failed_subjects,
       COALESCE(r.section_rank, 0)::int AS section_rank, COALESCE(r.class_rank, 0)::int AS class_rank,
       COALESCE((r.attendance_percent * 100)::bigint, -1)::bigint AS attendance_x100,
       COALESCE(r.teacher_remarks, '')::text AS teacher_remarks, COALESCE(r.principal_remarks, '')::text AS principal_remarks,
       r.published_at, (r.grace_total * 100)::bigint AS grace_x100, r.outcome_note,
       ack.acknowledged_at, COALESCE(ack.comment, '')::text AS ack_comment
FROM results r
JOIN enrollments en ON en.id = r.enrollment_id
JOIN students st ON st.id = en.student_id
JOIN classes c ON c.id = r.class_id
LEFT JOIN sections s ON s.id = r.section_id
LEFT JOIN result_acknowledgements ack ON ack.tenant_id = r.tenant_id AND ack.result_id = r.id
WHERE r.tenant_id = @tenant_id AND (r.exam_id = @exam_id::uuid OR r.aggregation_id = @aggregation_id::uuid)
  AND (@section_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR r.section_id = @section_id::uuid)
  AND (@class_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR r.class_id = @class_id::uuid)
  AND (@result_id::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR r.id = @result_id::uuid)
ORDER BY c.sort, c.name, s.name NULLS LAST, en.roll_no IS NULL, lpad(en.roll_no, 12, '0'), st.full_name;

-- name: ResSubjects :many
SELECT rs.result_id, rs.subject_id, sj.name AS subject_name, sj.code AS subject_code, rs.mode, rs.status,
       COALESCE((rs.obtained * 100)::bigint, -1)::bigint AS obtained_x100, COALESCE((rs.max * 100)::bigint, -1)::bigint AS max_x100,
       COALESCE((rs.pass_marks * 100)::bigint, -1)::bigint AS pass_x100, COALESCE((rs.percentage * 100)::bigint, -1)::bigint AS pct_x100,
       COALESCE(rs.grade, '')::text AS grade, COALESCE((rs.grade_point * 100)::bigint, -1)::bigint AS point_x100, rs.is_pass,
       (rs.grace * 100)::bigint AS grace_x100
FROM result_subjects rs JOIN subjects sj ON sj.id = rs.subject_id
WHERE rs.tenant_id = @tenant_id AND rs.result_id = ANY(@result_ids::uuid[])
ORDER BY rs.mode DESC, sj.name;

-- name: ResSource :one
-- Which exam or aggregation a result belongs to, and the user who is its section's class teacher.
SELECT r.id, COALESCE(r.exam_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS exam_id,
       COALESCE(r.aggregation_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS aggregation_id,
       COALESCE(x.branch_id, a.branch_id)::uuid AS branch_id, COALESCE(x.status, a.status)::text AS status,
       COALESCE(x.academic_year_id, a.academic_year_id)::uuid AS academic_year_id,
       COALESCE((SELECT e.user_id FROM sections s JOIN employees e ON e.id = s.class_teacher_id
                 WHERE s.id = r.section_id AND e.deleted_at IS NULL), '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS class_teacher_user_id,
       COALESCE(r.teacher_remarks, '')::text AS teacher_remarks, COALESCE(r.principal_remarks, '')::text AS principal_remarks
FROM results r
LEFT JOIN exams x ON x.id = r.exam_id
LEFT JOIN result_aggregations a ON a.id = r.aggregation_id
WHERE r.tenant_id = @tenant_id AND r.id = @id;

-- name: ResSetRemarks :exec
UPDATE results SET teacher_remarks = NULLIF(@teacher_remarks::text, ''), principal_remarks = NULLIF(@principal_remarks::text, '')
WHERE tenant_id = @tenant_id AND id = @id;

-- ── Aggregations ───────────────────────────────────────────────────────

-- name: AggList :many
SELECT a.id, a.name, a.class_ids, a.components, a.grading_scale_id, g.name AS grading_scale_name, a.status,
       a.computed_at, a.published_at, a.updated_at, a.kind,
       COALESCE(to_char(a.report_issue_date, 'YYYY-MM-DD'), '')::text AS report_issue_date
FROM result_aggregations a JOIN grading_scales g ON g.id = a.grading_scale_id
WHERE a.tenant_id = @tenant_id AND a.branch_id = @branch_id AND a.academic_year_id = @academic_year_id
ORDER BY a.created_at;

-- name: AggGet :one
SELECT a.id, a.branch_id, a.academic_year_id, a.name, a.class_ids, a.components, a.grading_scale_id,
       g.name AS grading_scale_name, g.type AS scale_type, a.status, a.computed_at, a.published_at, a.updated_at,
       y.status AS year_status, y.start_date AS year_start, y.end_date AS year_end,
       COALESCE(to_char(a.report_issue_date, 'YYYY-MM-DD'), '')::text AS report_issue_date, a.kind
FROM result_aggregations a
JOIN grading_scales g ON g.id = a.grading_scale_id
JOIN academic_years y ON y.id = a.academic_year_id
WHERE a.tenant_id = @tenant_id AND a.id = @id;

-- name: AggInsert :exec
INSERT INTO result_aggregations (id, tenant_id, branch_id, academic_year_id, name, class_ids, components,
                                 grading_scale_id, kind, created_by, updated_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @name, @class_ids::uuid[], @components, @grading_scale_id, @kind, @user_id, @user_id);

-- name: AggUpdate :exec
UPDATE result_aggregations SET name = @name, class_ids = @class_ids::uuid[], components = @components,
       grading_scale_id = @grading_scale_id, kind = @kind, status = 'draft', updated_by = @user_id
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AggSetState :exec
UPDATE result_aggregations SET status = @status, computed_at = sqlc.narg(computed_at), published_at = sqlc.narg(published_at),
       updated_by = @user_id
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AggDelete :exec
DELETE FROM result_aggregations WHERE tenant_id = @tenant_id AND id = @id;

-- name: AggExams :many
-- Candidate component exams: every exam of the branch and year with its classes.
SELECT x.id, x.name, x.status,
       COALESCE((a.default_weight * 100)::bigint, -1)::bigint AS weight_x100,
       COALESCE(array_agg(ec.class_id) FILTER (WHERE ec.class_id IS NOT NULL), '{}')::uuid[] AS class_ids
FROM exams x
JOIN assessment_types a ON a.id = x.assessment_type_id
LEFT JOIN exam_classes ec ON ec.exam_id = x.id
WHERE x.tenant_id = @tenant_id AND x.branch_id = @branch_id AND x.academic_year_id = @academic_year_id
GROUP BY x.id, a.default_weight
ORDER BY x.start_date NULLS LAST, x.name;

-- name: AggEnrollments :many
SELECT en.id AS enrollment_id, en.student_id, en.class_id,
       COALESCE(en.section_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS section_id
FROM enrollments en JOIN students st ON st.id = en.student_id AND st.deleted_at IS NULL
WHERE en.tenant_id = @tenant_id AND en.academic_year_id = @academic_year_id AND en.class_id = ANY(@class_ids::uuid[])
  AND en.status NOT IN ('transferred', 'left');

-- name: AggComponentResults :many
SELECT r.id, r.exam_id::uuid AS exam_id, r.enrollment_id, (r.percentage * 100)::bigint AS pct_x100,
       (r.total_max * 100)::bigint AS max_x100, r.result
FROM results r
WHERE r.tenant_id = @tenant_id AND r.exam_id = ANY(@exam_ids::uuid[]);

-- name: AggComponentSubjects :many
SELECT r.exam_id::uuid AS exam_id, r.enrollment_id, rs.subject_id, rs.mode, rs.status,
       COALESCE((rs.percentage * 100)::bigint, -1)::bigint AS pct_x100,
       COALESCE((rs.pass_marks / NULLIF(rs.max, 0) * 10000)::bigint, -1)::bigint AS pass_pct_x100,
       COALESCE(rs.grade, '')::text AS grade, sb.name AS subject_name
FROM result_subjects rs JOIN results r ON r.id = rs.result_id JOIN subjects sb ON sb.id = rs.subject_id
WHERE rs.tenant_id = @tenant_id AND r.exam_id = ANY(@exam_ids::uuid[]);

-- name: ResSetting :one
SELECT value FROM settings
WHERE tenant_id = @tenant_id AND key = @key AND (branch_id = sqlc.narg(branch_id) OR branch_id IS NULL)
ORDER BY branch_id NULLS LAST LIMIT 1;

-- name: ResExamState :one
SELECT computed_at, published_at FROM exams WHERE tenant_id = @tenant_id AND id = @id;

-- ── Families ──

-- name: ResGuardianOf :one
SELECT EXISTS (SELECT 1 FROM student_guardians sg JOIN guardians g ON g.id = sg.guardian_id
               JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id AND m.status = 'active'
               WHERE sg.tenant_id = @tenant_id AND sg.student_id = @student_id AND g.user_id = @user_id)::bool;

-- name: ResMyList :many
-- A student's published results, latest first.
SELECT r.id, (r.exam_id IS NOT NULL)::bool AS is_exam, COALESCE(x.name, a.name)::text AS title, y.name AS year_name,
       c.name AS class_name, (r.percentage * 100)::bigint AS pct_x100, COALESCE(r.grade, '')::text AS grade, r.result,
       COALESCE(r.section_rank, 0)::int AS section_rank, r.published_at, ack.acknowledged_at
FROM results r
JOIN enrollments en ON en.id = r.enrollment_id
JOIN classes c ON c.id = r.class_id
LEFT JOIN result_acknowledgements ack ON ack.tenant_id = r.tenant_id AND ack.result_id = r.id
LEFT JOIN exams x ON x.id = r.exam_id
LEFT JOIN result_aggregations a ON a.id = r.aggregation_id
JOIN academic_years y ON y.id = COALESCE(x.academic_year_id, a.academic_year_id)
WHERE r.tenant_id = @tenant_id AND en.student_id = @student_id AND r.published_at IS NOT NULL
ORDER BY r.published_at DESC;

-- name: ResOwner :one
-- The student a result belongs to and whether it's published.
SELECT en.student_id, (r.published_at IS NOT NULL)::bool AS published
FROM results r JOIN enrollments en ON en.id = r.enrollment_id
WHERE r.tenant_id = @tenant_id AND r.id = @id;

-- ── Result analysis (E6) ─────────────────────────────────────────────────

-- name: AnTeachers :many
-- The teacher of each section × subject (primary first), for teacher-wise results.
SELECT DISTINCT ON (ta.section_id, ta.subject_id) ta.section_id, ta.subject_id, e.id AS employee_id, e.full_name
FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
WHERE ta.tenant_id = @tenant_id AND ta.section_id = ANY(@section_ids::uuid[])
ORDER BY ta.section_id, ta.subject_id, (ta.role = 'primary') DESC, e.full_name;

-- name: AnCompareOptions :many
-- Exams of the same branch (any year) with results, newest first, to compare against.
SELECT x.id, x.name, y.name AS year_name, x.start_date
FROM exams x JOIN academic_years y ON y.id = x.academic_year_id
WHERE x.tenant_id = @tenant_id AND x.branch_id = @branch_id AND x.id <> @exam_id
  AND x.status IN ('computed', 'published', 'locked')
ORDER BY y.start_date DESC, x.start_date DESC NULLS LAST, x.created_at DESC
LIMIT 40;
