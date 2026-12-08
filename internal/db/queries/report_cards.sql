-- M10 report cards and co-scholastic grades (2.4 part 2).

-- name: RcSection :one
SELECT s.id, s.name, s.class_id, c.name AS class_name, c.branch_id, s.academic_year_id, y.status AS year_status,
       COALESCE((SELECT e.user_id FROM employees e WHERE e.id = s.class_teacher_id AND e.deleted_at IS NULL),
                '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS class_teacher_user_id
FROM sections s JOIN classes c ON c.id = s.class_id JOIN academic_years y ON y.id = s.academic_year_id
WHERE s.tenant_id = @tenant_id AND s.id = @id;

-- name: RcSectionStudents :many
SELECT en.id AS enrollment_id, st.full_name, st.admission_no, COALESCE(en.roll_no, '')::text AS roll_no
FROM enrollments en JOIN students st ON st.id = en.student_id AND st.deleted_at IS NULL
WHERE en.tenant_id = @tenant_id AND en.section_id = @section_id AND en.status NOT IN ('transferred', 'left')
ORDER BY en.roll_no IS NULL, lpad(en.roll_no, 12, '0'), st.full_name;

-- name: RcCoGrades :many
-- term_id = uuid.Nil → the whole-year grades (term_id IS NULL).
SELECT g.enrollment_id, g.area, g.grade
FROM co_scholastic_grades g
WHERE g.tenant_id = @tenant_id AND g.enrollment_id = ANY(@enrollment_ids::uuid[])
  AND g.term_id IS NOT DISTINCT FROM NULLIF(@term_id::uuid, '00000000-0000-0000-0000-000000000000'::uuid)
ORDER BY g.area;

-- name: RcDeleteCoGrades :exec
DELETE FROM co_scholastic_grades
WHERE tenant_id = @tenant_id AND enrollment_id = ANY(@enrollment_ids::uuid[])
  AND term_id IS NOT DISTINCT FROM NULLIF(@term_id::uuid, '00000000-0000-0000-0000-000000000000'::uuid);

-- name: RcInsertCoGrades :exec
INSERT INTO co_scholastic_grades (id, tenant_id, enrollment_id, term_id, area, grade, entered_by)
SELECT u.id, @tenant_id, u.enrollment_id, NULLIF(@term_id::uuid, '00000000-0000-0000-0000-000000000000'::uuid),
       u.area, u.grade, @user_id
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@enrollment_ids::uuid[]) AS enrollment_id, unnest(@areas::text[]) AS area, unnest(@grades::text[]) AS grade) AS u;

-- name: RcTermOf :one
SELECT t.id, t.name FROM terms t WHERE t.tenant_id = @tenant_id AND t.id = @id AND t.academic_year_id = @academic_year_id;

-- name: RcSetting :one
SELECT value FROM settings
WHERE tenant_id = @tenant_id AND key = @key AND (branch_id = sqlc.narg(branch_id) OR branch_id IS NULL)
ORDER BY branch_id NULLS LAST LIMIT 1;

-- name: RcHeader :one
-- School, branch and year for a report card header.
SELECT tn.name AS school_name, COALESCE(tn.motto, '')::text AS motto, COALESCE(tn.affiliation, '')::text AS affiliation,
       b.name AS branch_name, b.address, COALESCE(b.phone, '')::text AS phone, COALESCE(b.email::text, '')::text AS email,
       COALESCE((SELECT e.full_name FROM employees e WHERE e.id = b.principal_employee_id), '')::text AS principal_name,
       y.name AS year_name
FROM branches b JOIN tenants tn ON tn.id = b.tenant_id JOIN academic_years y ON y.id = @academic_year_id
WHERE b.tenant_id = @tenant_id AND b.id = @branch_id;

-- name: RcStudents :many
-- Student details for report cards.
SELECT en.id AS enrollment_id, st.dob,
       COALESCE((SELECT g.full_name FROM student_guardians sg JOIN guardians g ON g.id = sg.guardian_id
                 WHERE sg.student_id = st.id ORDER BY sg.relationship = 'father' DESC, sg.is_primary_contact DESC LIMIT 1), '')::text AS guardian_name,
       COALESCE((SELECT e.full_name FROM sections s JOIN employees e ON e.id = s.class_teacher_id WHERE s.id = en.section_id), '')::text AS class_teacher_name
FROM enrollments en JOIN students st ON st.id = en.student_id
WHERE en.tenant_id = @tenant_id AND en.id = ANY(@enrollment_ids::uuid[]);

-- name: RcSourceInfo :one
-- The exam or aggregation behind results: names, term and component exams.
SELECT COALESCE(x.name, a.name)::text AS name, COALESCE(x.branch_id, a.branch_id)::uuid AS branch_id,
       COALESCE(x.academic_year_id, a.academic_year_id)::uuid AS academic_year_id,
       COALESCE(x.term_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS term_id,
       COALESCE(t.name, '')::text AS term_name, COALESCE(x.status, a.status)::text AS status,
       COALESCE(a.components, '[]'::jsonb)::jsonb AS components,
       COALESCE(x.grading_scale_id, a.grading_scale_id)::uuid AS grading_scale_id,
       COALESCE(to_char(COALESCE(x.report_issue_date, a.report_issue_date), 'YYYY-MM-DD'), '')::text AS issue_date
FROM (SELECT 1) one
LEFT JOIN exams x ON x.tenant_id = @tenant_id AND x.id = @exam_id::uuid
LEFT JOIN result_aggregations a ON a.tenant_id = @tenant_id AND a.id = @aggregation_id::uuid
LEFT JOIN terms t ON t.id = x.term_id;

-- name: RcExamNames :many
SELECT x.id, x.name FROM exams x WHERE x.tenant_id = @tenant_id AND x.id = ANY(@ids::uuid[]);

-- name: RcComponentSubjects :many
-- Subject percentages of the component exams, for an aggregation report card's per-exam columns.
SELECT r.exam_id::uuid AS exam_id, r.enrollment_id, rs.subject_id, COALESCE(rs.grade, '')::text AS grade, rs.status,
       COALESCE((rs.percentage * 100)::bigint, -1)::bigint AS pct_x100
FROM result_subjects rs JOIN results r ON r.id = rs.result_id
WHERE rs.tenant_id = @tenant_id AND r.exam_id = ANY(@exam_ids::uuid[]) AND r.enrollment_id = ANY(@enrollment_ids::uuid[]);

-- name: RcNextClass :many
-- Classes of a branch in promotion order, for promotion suggestions.
SELECT c.id, c.name, c.sort FROM classes c
WHERE c.tenant_id = @tenant_id AND c.branch_id = @branch_id AND c.deleted_at IS NULL
ORDER BY c.sort, c.name;

-- name: RcAchievements :many
-- Achievements to print on report cards: those of the students in the year marked for the report (D069).
SELECT en.id AS enrollment_id, a.title, a.level, COALESCE(a.position, '')::text AS position, a.achieved_on
FROM enrollments en
JOIN achievements a ON a.tenant_id = en.tenant_id AND a.student_id = en.student_id
                   AND a.academic_year_id = en.academic_year_id AND a.show_on_report
WHERE en.tenant_id = @tenant_id AND en.id = ANY(@enrollment_ids::uuid[])
ORDER BY a.achieved_on;
