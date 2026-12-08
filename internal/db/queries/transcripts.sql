-- Cumulative results and transcripts (E10, D103).

-- name: TrStudent :one
-- A student with their latest enrollment (branch, class, section) for the transcript header.
SELECT st.id, st.full_name, st.admission_no, to_char(st.dob, 'YYYY-MM-DD')::text AS dob, st.gender,
       to_char(st.admission_date, 'YYYY-MM-DD')::text AS admission_date, st.status,
       c.branch_id, b.name AS branch_name, c.name AS class_name, COALESCE(s.name, '')::text AS section_name,
       COALESCE(en.roll_no, '')::text AS roll_no
FROM students st
JOIN LATERAL (SELECT e.* FROM enrollments e JOIN academic_years y ON y.id = e.academic_year_id
              WHERE e.student_id = st.id ORDER BY y.start_date DESC, e.created_at DESC LIMIT 1) en ON true
JOIN classes c ON c.id = en.class_id
JOIN branches b ON b.id = c.branch_id
LEFT JOIN sections s ON s.id = en.section_id
WHERE st.tenant_id = @tenant_id AND st.id = @id AND st.deleted_at IS NULL;

-- name: TrResults :many
-- Published results of the students across all years: exams and combined results, oldest year first.
SELECT r.id, en.student_id, (r.exam_id IS NOT NULL)::bool AS is_exam, COALESCE(x.name, a.name)::text AS title,
       COALESCE(a.kind, 'exam')::text AS kind, y.id AS year_id, y.name AS year_name, y.start_date AS year_start,
       c.name AS class_name, COALESCE(s.name, '')::text AS section_name,
       (r.percentage * 100)::bigint AS pct_x100, COALESCE((r.gpa * 100)::bigint, -1)::bigint AS gpa_x100,
       COALESCE(r.grade, '')::text AS grade, r.result, COALESCE(r.section_rank, 0)::int AS section_rank,
       (r.total_obtained * 100)::bigint AS obtained_x100, (r.total_max * 100)::bigint AS max_x100,
       COALESCE(x.start_date, r.published_at::date)::date AS sort_date, r.published_at
FROM results r
JOIN enrollments en ON en.id = r.enrollment_id
JOIN classes c ON c.id = r.class_id
LEFT JOIN sections s ON s.id = r.section_id
LEFT JOIN exams x ON x.id = r.exam_id
LEFT JOIN result_aggregations a ON a.id = r.aggregation_id
JOIN academic_years y ON y.id = COALESCE(x.academic_year_id, a.academic_year_id)
WHERE r.tenant_id = @tenant_id AND en.student_id = ANY(@student_ids::uuid[]) AND r.published_at IS NOT NULL
ORDER BY y.start_date, sort_date, r.published_at;

-- name: TrSectionStudents :many
-- The students in a section this year, in roll order.
SELECT st.id, st.full_name, st.admission_no, COALESCE(en.roll_no, '')::text AS roll_no
FROM enrollments en JOIN students st ON st.id = en.student_id AND st.deleted_at IS NULL
WHERE en.tenant_id = @tenant_id AND en.section_id = @section_id AND en.status NOT IN ('transferred', 'left')
ORDER BY NULLIF(regexp_replace(COALESCE(en.roll_no, ''), '\D', '', 'g'), '')::int NULLS LAST, st.full_name;

-- name: TrSection :one
SELECT s.id, s.name, c.name AS class_name, c.branch_id, y.name AS year_name
FROM sections s JOIN classes c ON c.id = s.class_id JOIN academic_years y ON y.id = s.academic_year_id
WHERE s.tenant_id = @tenant_id AND s.id = @id;

-- name: TrSetKind :exec
UPDATE result_aggregations SET kind = @kind, updated_by = @user_id WHERE tenant_id = @tenant_id AND id = @id;

-- name: TrSchool :one
SELECT t.name, COALESCE(t.timezone, '')::text AS timezone FROM tenants t WHERE t.id = @id;
