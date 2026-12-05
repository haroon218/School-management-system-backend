-- M11 Homework (3.10, D056).

-- name: LnSection :one
SELECT s.id, s.name, s.academic_year_id, c.id AS class_id, c.name AS class_name, c.branch_id, y.status AS year_status
FROM sections s
JOIN classes c ON c.id = s.class_id AND c.deleted_at IS NULL
JOIN academic_years y ON y.id = s.academic_year_id
WHERE s.tenant_id = @tenant_id AND s.id = @id;

-- name: LnClassSubject :one
-- The subject's name when it is taught in the class that year.
SELECT sj.name FROM class_subjects cs JOIN subjects sj ON sj.id = cs.subject_id
WHERE cs.tenant_id = @tenant_id AND cs.class_id = @class_id AND cs.academic_year_id = @academic_year_id
  AND cs.subject_id = @subject_id;

-- name: LnTeaches :one
-- Whether the user is a subject teacher (primary or assistant) of the section for the subject.
SELECT EXISTS (SELECT 1 FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
               WHERE ta.tenant_id = @tenant_id AND ta.section_id = @section_id AND ta.subject_id = @subject_id
                 AND e.user_id = @user_id AND e.deleted_at IS NULL)::bool;

-- name: LnInsertHomework :exec
INSERT INTO homework (id, tenant_id, branch_id, academic_year_id, section_id, subject_id, title, description,
                      assigned_on, due_at, max_marks, allow_late, status, published_at, attachments, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @section_id, @subject_id, @title, sqlc.narg(description),
        @assigned_on, @due_at, sqlc.narg(max_marks), @allow_late, @status, sqlc.narg(published_at), @attachments, @created_by);

-- name: LnUpdateHomework :exec
UPDATE homework SET section_id = @section_id, subject_id = @subject_id, branch_id = @branch_id,
    academic_year_id = @academic_year_id, title = @title, description = sqlc.narg(description),
    assigned_on = @assigned_on, due_at = @due_at, max_marks = sqlc.narg(max_marks), allow_late = @allow_late,
    attachments = @attachments
WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnPublishHomework :exec
UPDATE homework SET status = 'published', published_at = now() WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnDeleteHomework :exec
DELETE FROM homework WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnHomework :one
SELECT h.*, s.name AS section_name, c.name AS class_name, sj.name AS subject_name, b.name AS branch_name,
       COALESCE(u.full_name, '')::text AS created_by_name,
       (SELECT count(*) FROM homework_submissions x WHERE x.homework_id = h.id)::int AS submitted_count,
       (SELECT count(*) FROM homework_submissions x WHERE x.homework_id = h.id AND x.status = 'graded')::int AS graded_count
FROM homework h
JOIN sections s ON s.id = h.section_id
JOIN classes c ON c.id = s.class_id
JOIN subjects sj ON sj.id = h.subject_id
JOIN branches b ON b.id = h.branch_id
LEFT JOIN users u ON u.id = h.created_by
WHERE h.tenant_id = @tenant_id AND h.id = @id;

-- name: LnHomeworkList :many
-- Newest due first. teacher_id (a user) limits to homework for sections/subjects they teach or set.
SELECT h.id, h.section_id, s.name AS section_name, c.name AS class_name, h.subject_id, sj.name AS subject_name,
       h.branch_id, h.title, h.assigned_on, h.due_at, h.max_marks, h.allow_late, h.status, h.published_at,
       cardinality(h.attachments)::int AS attachment_count,
       (SELECT count(*) FROM homework_submissions x WHERE x.homework_id = h.id)::int AS submitted_count,
       (SELECT count(*) FROM homework_submissions x WHERE x.homework_id = h.id AND x.status = 'graded')::int AS graded_count,
       (SELECT count(*) FROM enrollments en WHERE en.section_id = h.section_id AND en.status = 'active')::int AS student_count
FROM homework h
JOIN sections s ON s.id = h.section_id
JOIN classes c ON c.id = s.class_id
JOIN subjects sj ON sj.id = h.subject_id
WHERE h.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR h.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR h.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(section_id)::uuid IS NULL OR h.section_id = sqlc.narg(section_id)::uuid)
  AND (sqlc.narg(subject_id)::uuid IS NULL OR h.subject_id = sqlc.narg(subject_id)::uuid)
  AND (sqlc.narg(status)::text IS NULL OR h.status = sqlc.narg(status)::text)
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR h.due_at >= sqlc.narg(from_at)::timestamptz)
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR h.due_at < sqlc.narg(to_at)::timestamptz)
  AND (sqlc.narg(teacher_id)::uuid IS NULL OR h.created_by = sqlc.narg(teacher_id)::uuid
       OR EXISTS (SELECT 1 FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
                  WHERE ta.section_id = h.section_id AND ta.subject_id = h.subject_id
                    AND e.user_id = sqlc.narg(teacher_id)::uuid AND e.deleted_at IS NULL))
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL OR (h.due_at, h.id) < (sqlc.narg(cursor_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY h.due_at DESC, h.id DESC
LIMIT @lim;

-- name: LnFiles :many
SELECT id, file_name, mime, size_bytes FROM files
WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]) AND deleted_at IS NULL AND status = 'ready';

-- name: LnRoster :many
-- Students currently in the section, plus anyone who already has a submission, with their submission.
SELECT st.id AS student_id, st.admission_no, st.full_name, COALESCE(en.roll_no, '')::text AS roll_no,
       x.id AS submission_id, x.status, x.submitted_at, x.late, x.content, x.attachments, x.marks, x.feedback,
       x.graded_at, COALESCE(gu.full_name, '')::text AS graded_by_name
FROM students st
LEFT JOIN enrollments en ON en.student_id = st.id AND en.section_id = @section_id AND en.status = 'active'
LEFT JOIN homework_submissions x ON x.homework_id = @homework_id AND x.student_id = st.id
LEFT JOIN users gu ON gu.id = x.graded_by
WHERE st.tenant_id = @tenant_id AND st.deleted_at IS NULL AND (en.id IS NOT NULL OR x.id IS NOT NULL)
ORDER BY en.roll_no NULLS LAST, st.full_name;

-- name: LnInSection :one
SELECT EXISTS (SELECT 1 FROM enrollments WHERE tenant_id = @tenant_id AND student_id = @student_id
               AND section_id = @section_id AND status = 'active')::bool;

-- name: LnSubmission :one
SELECT * FROM homework_submissions WHERE tenant_id = @tenant_id AND homework_id = @homework_id AND student_id = @student_id;

-- name: LnSaveSubmission :exec
-- A new or replaced submission (a resubmission clears any earlier grade).
INSERT INTO homework_submissions (id, tenant_id, homework_id, student_id, status, submitted_at, submitted_by,
                                  content, attachments, late)
VALUES (@id, @tenant_id, @homework_id, @student_id, @status, @submitted_at, @submitted_by, sqlc.narg(content),
        @attachments, @late)
ON CONFLICT (homework_id, student_id) DO UPDATE SET status = EXCLUDED.status, submitted_at = EXCLUDED.submitted_at,
    submitted_by = EXCLUDED.submitted_by, content = EXCLUDED.content, attachments = EXCLUDED.attachments,
    late = EXCLUDED.late, marks = NULL, graded_by = NULL, graded_at = NULL;

-- name: LnReview :exec
UPDATE homework_submissions SET status = @status, marks = sqlc.narg(marks), feedback = sqlc.narg(feedback),
    graded_by = @graded_by, graded_at = now()
WHERE tenant_id = @tenant_id AND homework_id = @homework_id AND student_id = @student_id;

-- name: LnSubmissionCount :one
SELECT count(*)::int FROM homework_submissions WHERE tenant_id = @tenant_id AND homework_id = @homework_id;

-- name: LnMyChildren :many
-- The students a portal user is an active guardian of, with their current section.
SELECT st.id AS student_id, st.full_name, en.section_id, s.name AS section_name, c.name AS class_name
FROM guardians g
JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id AND m.status = 'active'
JOIN student_guardians sg ON sg.guardian_id = g.id
JOIN students st ON st.id = sg.student_id AND st.deleted_at IS NULL
LEFT JOIN enrollments en ON en.student_id = st.id AND en.status = 'active'
LEFT JOIN sections s ON s.id = en.section_id
LEFT JOIN classes c ON c.id = s.class_id
WHERE g.tenant_id = @tenant_id AND g.user_id = @user_id AND g.deleted_at IS NULL
ORDER BY st.full_name;

-- name: LnMyHomework :many
-- Published homework of a section with the student's submission, newest due first.
SELECT h.id, h.subject_id, sj.name AS subject_name, h.title, h.assigned_on, h.due_at, h.max_marks, h.allow_late,
       cardinality(h.attachments)::int AS attachment_count,
       x.status AS submission_status, x.submitted_at, x.marks
FROM homework h
JOIN subjects sj ON sj.id = h.subject_id
LEFT JOIN homework_submissions x ON x.homework_id = h.id AND x.student_id = @student_id
WHERE h.tenant_id = @tenant_id AND h.section_id = @section_id AND h.status = 'published'
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL OR (h.due_at, h.id) < (sqlc.narg(cursor_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY h.due_at DESC, h.id DESC
LIMIT @lim;

-- name: LnTenantZone :one
SELECT timezone FROM tenants WHERE id = @id;

-- name: LnTargets :many
-- Section subjects of active years the caller may set homework for: all of them (user_id = NULL) or those they teach.
SELECT s.id AS section_id, s.name AS section_name, c.id AS class_id, c.name AS class_name, c.branch_id,
       sj.id AS subject_id, sj.name AS subject_name
FROM sections s
JOIN classes c ON c.id = s.class_id AND c.deleted_at IS NULL
JOIN academic_years y ON y.id = s.academic_year_id AND y.status = 'active'
JOIN class_subjects cs ON cs.class_id = c.id AND cs.academic_year_id = s.academic_year_id
JOIN subjects sj ON sj.id = cs.subject_id
WHERE s.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR c.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(user_id)::uuid IS NULL OR EXISTS (
        SELECT 1 FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
        WHERE ta.section_id = s.id AND ta.subject_id = sj.id AND e.user_id = sqlc.narg(user_id)::uuid AND e.deleted_at IS NULL))
ORDER BY c.name, s.name, sj.name;
