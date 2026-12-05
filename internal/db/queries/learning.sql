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

-- M11 Study materials and quizzes (3.11, D057).

-- name: LnContentTargets :many
-- Section subjects of active years the caller may add content for: all (user_id = NULL) or those they teach.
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

-- name: LnClassTarget :one
-- A class with the subject taught in its active year.
SELECT c.id, c.name, c.branch_id, cs.academic_year_id, sj.name AS subject_name
FROM classes c
JOIN class_subjects cs ON cs.class_id = c.id AND cs.subject_id = @subject_id
JOIN academic_years y ON y.id = cs.academic_year_id AND y.status = 'active'
JOIN subjects sj ON sj.id = cs.subject_id
WHERE c.tenant_id = @tenant_id AND c.id = @class_id AND c.deleted_at IS NULL
LIMIT 1;

-- name: LnTeachesClass :one
-- Whether the user teaches the subject in any section of the class.
SELECT EXISTS (SELECT 1 FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
               JOIN sections s ON s.id = ta.section_id
               WHERE ta.tenant_id = @tenant_id AND s.class_id = @class_id AND ta.subject_id = @subject_id
                 AND e.user_id = @user_id AND e.deleted_at IS NULL)::bool;

-- name: LnInsertMaterial :exec
INSERT INTO study_materials (id, tenant_id, branch_id, academic_year_id, class_id, subject_id, title, description, kind,
                             file_id, url, body, published, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @class_id, @subject_id, @title, sqlc.narg(description), @kind,
        sqlc.narg(file_id), sqlc.narg(url), sqlc.narg(body), @published, @created_by);

-- name: LnUpdateMaterial :exec
UPDATE study_materials SET title = @title, description = sqlc.narg(description), kind = @kind, file_id = sqlc.narg(file_id),
    url = sqlc.narg(url), body = sqlc.narg(body), published = @published
WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnDeleteMaterial :exec
DELETE FROM study_materials WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnMaterial :one
SELECT m.*, c.name AS class_name, sj.name AS subject_name, COALESCE(u.full_name, '')::text AS created_by_name,
       f.file_name, f.mime, f.size_bytes
FROM study_materials m
JOIN classes c ON c.id = m.class_id
JOIN subjects sj ON sj.id = m.subject_id
LEFT JOIN users u ON u.id = m.created_by
LEFT JOIN files f ON f.id = m.file_id
WHERE m.tenant_id = @tenant_id AND m.id = @id;

-- name: LnMaterialList :many
-- Newest first. teacher_id limits to materials of class subjects they teach, or that they added.
SELECT m.id, m.branch_id, m.class_id, c.name AS class_name, m.subject_id, sj.name AS subject_name, m.title, m.description,
       m.kind, m.published, m.created_at, COALESCE(u.full_name, '')::text AS created_by_name, m.url,
       m.file_id, f.file_name, f.mime, f.size_bytes
FROM study_materials m
JOIN classes c ON c.id = m.class_id
JOIN subjects sj ON sj.id = m.subject_id
LEFT JOIN users u ON u.id = m.created_by
LEFT JOIN files f ON f.id = m.file_id
WHERE m.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR m.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(class_id)::uuid IS NULL OR m.class_id = sqlc.narg(class_id)::uuid)
  AND (sqlc.narg(subject_id)::uuid IS NULL OR m.subject_id = sqlc.narg(subject_id)::uuid)
  AND (sqlc.narg(teacher_id)::uuid IS NULL OR m.created_by = sqlc.narg(teacher_id)::uuid
       OR EXISTS (SELECT 1 FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
                  JOIN sections s ON s.id = ta.section_id
                  WHERE s.class_id = m.class_id AND ta.subject_id = m.subject_id
                    AND e.user_id = sqlc.narg(teacher_id)::uuid AND e.deleted_at IS NULL))
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL OR (m.created_at, m.id) < (sqlc.narg(cursor_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY m.created_at DESC, m.id DESC
LIMIT @lim;

-- name: LnMyMaterials :many
-- Published materials of a class, optionally one subject, newest first.
SELECT m.id, m.subject_id, sj.name AS subject_name, m.title, m.description, m.kind, m.url, m.body, m.created_at,
       f.file_name, f.mime, f.size_bytes, m.file_id
FROM study_materials m
JOIN subjects sj ON sj.id = m.subject_id
LEFT JOIN files f ON f.id = m.file_id
WHERE m.tenant_id = @tenant_id AND m.class_id = @class_id AND m.published
  AND (sqlc.narg(subject_id)::uuid IS NULL OR m.subject_id = sqlc.narg(subject_id)::uuid)
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL OR (m.created_at, m.id) < (sqlc.narg(cursor_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY m.created_at DESC, m.id DESC
LIMIT @lim;

-- name: LnStudentClass :one
SELECT s.class_id FROM sections s WHERE s.tenant_id = @tenant_id AND s.id = @section_id;

-- name: LnInsertQuiz :exec
INSERT INTO quizzes (id, tenant_id, branch_id, academic_year_id, section_id, subject_id, title, instructions, opens_at,
                     closes_at, duration_min, max_attempts, shuffle, status, published_at, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @section_id, @subject_id, @title, sqlc.narg(instructions), @opens_at,
        @closes_at, sqlc.narg(duration_min), @max_attempts, @shuffle, @status, sqlc.narg(published_at), @created_by);

-- name: LnUpdateQuiz :exec
UPDATE quizzes SET section_id = @section_id, subject_id = @subject_id, branch_id = @branch_id,
    academic_year_id = @academic_year_id, title = @title, instructions = sqlc.narg(instructions), opens_at = @opens_at,
    closes_at = @closes_at, duration_min = sqlc.narg(duration_min), max_attempts = @max_attempts, shuffle = @shuffle
WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnPublishQuiz :exec
UPDATE quizzes SET status = 'published', published_at = now() WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnSetQuizTotal :exec
UPDATE quizzes z SET total_marks = (SELECT COALESCE(sum(qq.marks), 0) FROM quiz_questions qq WHERE qq.quiz_id = z.id)
WHERE z.tenant_id = @tenant_id AND z.id = @id;

-- name: LnDeleteQuiz :exec
DELETE FROM quizzes WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnQuiz :one
SELECT z.*, s.name AS section_name, c.name AS class_name, sj.name AS subject_name, b.name AS branch_name,
       COALESCE(u.full_name, '')::text AS created_by_name,
       (SELECT count(*) FROM quiz_questions qq WHERE qq.quiz_id = z.id)::int AS question_count,
       (SELECT count(*) FROM quiz_attempts a WHERE a.quiz_id = z.id)::int AS attempt_count
FROM quizzes z
JOIN sections s ON s.id = z.section_id
JOIN classes c ON c.id = s.class_id
JOIN subjects sj ON sj.id = z.subject_id
JOIN branches b ON b.id = z.branch_id
LEFT JOIN users u ON u.id = z.created_by
WHERE z.tenant_id = @tenant_id AND z.id = @id;

-- name: LnQuizList :many
SELECT z.id, z.branch_id, z.section_id, s.name AS section_name, c.name AS class_name, z.subject_id, sj.name AS subject_name,
       z.title, z.opens_at, z.closes_at, z.duration_min, z.max_attempts, z.status, z.total_marks,
       (SELECT count(*) FROM quiz_questions qq WHERE qq.quiz_id = z.id)::int AS question_count,
       (SELECT count(DISTINCT a.student_id) FROM quiz_attempts a WHERE a.quiz_id = z.id)::int AS taken_count,
       (SELECT count(*) FROM enrollments en WHERE en.section_id = z.section_id AND en.status = 'active')::int AS student_count
FROM quizzes z
JOIN sections s ON s.id = z.section_id
JOIN classes c ON c.id = s.class_id
JOIN subjects sj ON sj.id = z.subject_id
WHERE z.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR z.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(section_id)::uuid IS NULL OR z.section_id = sqlc.narg(section_id)::uuid)
  AND (sqlc.narg(subject_id)::uuid IS NULL OR z.subject_id = sqlc.narg(subject_id)::uuid)
  AND (sqlc.narg(status)::text IS NULL OR z.status = sqlc.narg(status)::text)
  AND (sqlc.narg(teacher_id)::uuid IS NULL OR z.created_by = sqlc.narg(teacher_id)::uuid
       OR EXISTS (SELECT 1 FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
                  WHERE ta.section_id = z.section_id AND ta.subject_id = z.subject_id
                    AND e.user_id = sqlc.narg(teacher_id)::uuid AND e.deleted_at IS NULL))
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL OR (z.opens_at, z.id) < (sqlc.narg(cursor_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY z.opens_at DESC, z.id DESC
LIMIT @lim;

-- name: LnDeleteQuestions :exec
DELETE FROM quiz_questions WHERE tenant_id = @tenant_id AND quiz_id = @quiz_id;

-- name: LnInsertQuestion :exec
INSERT INTO quiz_questions (id, tenant_id, quiz_id, sort, kind, prompt, options, answer, marks)
VALUES (@id, @tenant_id, @quiz_id, @sort, @kind, @prompt, @options, @answer, @marks);

-- name: LnQuestions :many
SELECT id, sort, kind, prompt, options, answer, marks FROM quiz_questions
WHERE tenant_id = @tenant_id AND quiz_id = @quiz_id ORDER BY sort;

-- name: LnAttempts :many
SELECT * FROM quiz_attempts WHERE tenant_id = @tenant_id AND quiz_id = @quiz_id AND student_id = @student_id
ORDER BY attempt_no;

-- name: LnAttempt :one
SELECT * FROM quiz_attempts WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnInsertAttempt :exec
INSERT INTO quiz_attempts (id, tenant_id, quiz_id, student_id, attempt_no, started_by, started_at, deadline_at, question_order)
VALUES (@id, @tenant_id, @quiz_id, @student_id, @attempt_no, @started_by, @started_at, @deadline_at, @question_order);

-- name: LnSaveAnswers :exec
UPDATE quiz_attempts SET answers = @answers WHERE tenant_id = @tenant_id AND id = @id AND submitted_at IS NULL;

-- name: LnFinishAttempt :exec
UPDATE quiz_attempts SET answers = @answers, submitted_at = @submitted_at, score = @score
WHERE tenant_id = @tenant_id AND id = @id AND submitted_at IS NULL;

-- name: LnExpiredAttempts :many
-- Unsubmitted attempts whose time ran out, of one quiz or one student.
SELECT * FROM quiz_attempts
WHERE tenant_id = @tenant_id AND submitted_at IS NULL AND deadline_at < @cutoff
  AND (sqlc.narg(quiz_id)::uuid IS NULL OR quiz_id = sqlc.narg(quiz_id)::uuid)
  AND (sqlc.narg(student_id)::uuid IS NULL OR student_id = sqlc.narg(student_id)::uuid)
FOR UPDATE;

-- name: LnQuizRoster :many
-- Students in the section, plus anyone who attempted, with their attempts summarised.
SELECT st.id AS student_id, st.admission_no, st.full_name, COALESCE(en.roll_no, '')::text AS roll_no,
       count(a.id)::int AS attempts,
       COALESCE(max(a.score), -1)::smallint AS best_score, -- -1: none
       COALESCE(max(a.submitted_at), 'epoch')::timestamptz AS last_submitted_at, -- epoch: none
       bool_or(a.id IS NOT NULL AND a.submitted_at IS NULL)::bool AS in_progress
FROM students st
LEFT JOIN enrollments en ON en.student_id = st.id AND en.section_id = @section_id AND en.status = 'active'
LEFT JOIN quiz_attempts a ON a.quiz_id = @quiz_id AND a.student_id = st.id
WHERE st.tenant_id = @tenant_id AND st.deleted_at IS NULL
  AND (en.id IS NOT NULL OR EXISTS (SELECT 1 FROM quiz_attempts x WHERE x.quiz_id = @quiz_id AND x.student_id = st.id))
GROUP BY st.id, st.admission_no, st.full_name, en.roll_no
ORDER BY en.roll_no NULLS LAST, st.full_name;

-- name: LnQuizAttempts :many
SELECT * FROM quiz_attempts WHERE tenant_id = @tenant_id AND quiz_id = @quiz_id ORDER BY student_id, attempt_no;

-- name: LnMyQuizzes :many
-- Published quizzes of a section with the student's attempts summarised, latest opening first.
SELECT z.id, z.subject_id, sj.name AS subject_name, z.title, z.opens_at, z.closes_at, z.duration_min, z.max_attempts,
       z.total_marks, (SELECT count(*) FROM quiz_questions qq WHERE qq.quiz_id = z.id)::int AS question_count,
       (SELECT count(*) FROM quiz_attempts a WHERE a.quiz_id = z.id AND a.student_id = @student_id)::int AS attempts,
       COALESCE((SELECT max(a.score) FROM quiz_attempts a WHERE a.quiz_id = z.id AND a.student_id = @student_id), -1)::smallint AS best_score,
       EXISTS (SELECT 1 FROM quiz_attempts a WHERE a.quiz_id = z.id AND a.student_id = @student_id
               AND a.submitted_at IS NULL)::bool AS in_progress
FROM quizzes z
JOIN subjects sj ON sj.id = z.subject_id
WHERE z.tenant_id = @tenant_id AND z.section_id = @section_id AND z.status = 'published'
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL OR (z.opens_at, z.id) < (sqlc.narg(cursor_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY z.opens_at DESC, z.id DESC
LIMIT @lim;

-- ── Syllabus and lesson plans (3.12, D058) ──

-- name: LnClassYear :one
-- A class with the subject taught in the given year (or its active year when academic_year_id is NULL).
SELECT c.id, c.name, c.branch_id, cs.academic_year_id, sj.name AS subject_name, y.status AS year_status
FROM classes c
JOIN class_subjects cs ON cs.class_id = c.id AND cs.subject_id = @subject_id
JOIN academic_years y ON y.id = cs.academic_year_id
JOIN subjects sj ON sj.id = cs.subject_id
WHERE c.tenant_id = @tenant_id AND c.id = @class_id AND c.deleted_at IS NULL
  AND (cs.academic_year_id = sqlc.narg(academic_year_id)::uuid OR (sqlc.narg(academic_year_id)::uuid IS NULL AND y.status = 'active'))
LIMIT 1;

-- name: LnUnits :many
-- The syllabus of a class subject in a year; done figures count lesson plans of one section (or none when NULL).
SELECT u.id, u.parent_id, u.title, u.sort, u.planned_periods,
       (SELECT count(*) FROM lesson_plans lp WHERE lp.syllabus_unit_id = u.id)::int AS plan_count,
       (SELECT COALESCE(sum(lp.periods), 0) FROM lesson_plans lp WHERE lp.syllabus_unit_id = u.id AND lp.status = 'done'
          AND lp.section_id = sqlc.narg(section_id)::uuid)::int AS done_periods,
       (SELECT count(*) FROM lesson_plans lp WHERE lp.syllabus_unit_id = u.id AND lp.status = 'planned'
          AND lp.section_id = sqlc.narg(section_id)::uuid)::int AS planned_count,
       (SELECT COALESCE(to_char(max(lp.planned_date), 'YYYY-MM-DD'), '') FROM lesson_plans lp
          WHERE lp.syllabus_unit_id = u.id AND lp.status = 'done' AND lp.section_id = sqlc.narg(section_id)::uuid)::text AS last_done
FROM syllabus_units u
WHERE u.tenant_id = @tenant_id AND u.class_id = @class_id AND u.subject_id = @subject_id
  AND u.academic_year_id = @academic_year_id
ORDER BY u.sort, u.created_at;

-- name: LnUnit :one
SELECT u.*, y.status AS year_status,
       (SELECT count(*) FROM syllabus_units ch WHERE ch.parent_id = u.id)::int AS child_count
FROM syllabus_units u JOIN academic_years y ON y.id = u.academic_year_id
WHERE u.tenant_id = @tenant_id AND u.id = @id;

-- name: LnNextUnitSort :one
SELECT (COALESCE(max(sort), -1) + 1)::smallint FROM syllabus_units
WHERE tenant_id = @tenant_id AND class_id = @class_id AND subject_id = @subject_id
  AND academic_year_id = @academic_year_id AND parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)::uuid;

-- name: LnInsertUnit :exec
INSERT INTO syllabus_units (id, tenant_id, branch_id, academic_year_id, class_id, subject_id, parent_id, title, sort,
                            planned_periods, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @class_id, @subject_id, sqlc.narg(parent_id), @title, @sort,
        sqlc.narg(planned_periods), @created_by);

-- name: LnUpdateUnit :exec
UPDATE syllabus_units SET title = @title, planned_periods = sqlc.narg(planned_periods)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnSetUnitSort :exec
UPDATE syllabus_units SET sort = @sort WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnUnitUsed :one
-- Whether lesson plans point at the unit or one of its topics.
SELECT EXISTS (SELECT 1 FROM lesson_plans lp JOIN syllabus_units u ON u.id = lp.syllabus_unit_id
               WHERE lp.tenant_id = @tenant_id AND (u.id = @id OR u.parent_id = @id))::bool;

-- name: LnDeleteUnit :exec
DELETE FROM syllabus_units WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnSiblingUnits :many
SELECT id FROM syllabus_units
WHERE tenant_id = @tenant_id AND class_id = @class_id AND subject_id = @subject_id
  AND academic_year_id = @academic_year_id AND parent_id IS NOT DISTINCT FROM sqlc.narg(parent_id)::uuid
ORDER BY sort, created_at;

-- name: LnCopyUnits :many
-- Units of another year of the same class subject, parents first (for "copy from last year").
SELECT u.id, u.parent_id, u.title, u.sort, u.planned_periods FROM syllabus_units u
WHERE u.tenant_id = @tenant_id AND u.class_id = @class_id AND u.subject_id = @subject_id
  AND u.academic_year_id = @academic_year_id
ORDER BY (u.parent_id IS NOT NULL), u.sort, u.created_at;

-- name: LnPreviousYear :one
-- The newest other year in which the class taught the subject and had a syllabus.
SELECT u.academic_year_id FROM syllabus_units u JOIN academic_years y ON y.id = u.academic_year_id
WHERE u.tenant_id = @tenant_id AND u.class_id = @class_id AND u.subject_id = @subject_id
  AND u.academic_year_id <> @academic_year_id
ORDER BY y.start_date DESC LIMIT 1;

-- name: LnInsertPlan :exec
INSERT INTO lesson_plans (id, tenant_id, branch_id, academic_year_id, section_id, subject_id, syllabus_unit_id, planned_date,
                          periods, title, objectives, content, resources, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @section_id, @subject_id, sqlc.narg(syllabus_unit_id), @planned_date,
        @periods, @title, sqlc.narg(objectives), sqlc.narg(content), sqlc.narg(resources), @created_by);

-- name: LnUpdatePlan :exec
UPDATE lesson_plans SET section_id = @section_id, subject_id = @subject_id, branch_id = @branch_id,
    academic_year_id = @academic_year_id, syllabus_unit_id = sqlc.narg(syllabus_unit_id), planned_date = @planned_date,
    periods = @periods, title = @title, objectives = sqlc.narg(objectives), content = sqlc.narg(content),
    resources = sqlc.narg(resources)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnSetPlanStatus :exec
UPDATE lesson_plans SET status = @status, completed_at = sqlc.narg(completed_at), reflection = sqlc.narg(reflection)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnDeletePlan :exec
DELETE FROM lesson_plans WHERE tenant_id = @tenant_id AND id = @id;

-- name: LnPlan :one
SELECT lp.*, s.name AS section_name, c.id AS class_id, c.name AS class_name, sj.name AS subject_name,
       COALESCE(u.title, '')::text AS unit_title, COALESCE(pu.title, '')::text AS parent_unit_title,
       COALESCE(us.full_name, '')::text AS created_by_name, y.status AS year_status
FROM lesson_plans lp
JOIN sections s ON s.id = lp.section_id
JOIN classes c ON c.id = s.class_id
JOIN subjects sj ON sj.id = lp.subject_id
JOIN academic_years y ON y.id = lp.academic_year_id
LEFT JOIN syllabus_units u ON u.id = lp.syllabus_unit_id
LEFT JOIN syllabus_units pu ON pu.id = u.parent_id
LEFT JOIN users us ON us.id = lp.created_by
WHERE lp.tenant_id = @tenant_id AND lp.id = @id;

-- name: LnPlanList :many
SELECT lp.id, lp.branch_id, lp.section_id, s.name AS section_name, c.name AS class_name, lp.subject_id,
       sj.name AS subject_name, lp.syllabus_unit_id, COALESCE(u.title, '')::text AS unit_title, lp.planned_date,
       lp.periods, lp.title, lp.status, lp.completed_at
FROM lesson_plans lp
JOIN sections s ON s.id = lp.section_id
JOIN classes c ON c.id = s.class_id
JOIN subjects sj ON sj.id = lp.subject_id
LEFT JOIN syllabus_units u ON u.id = lp.syllabus_unit_id
WHERE lp.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR lp.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(section_id)::uuid IS NULL OR lp.section_id = sqlc.narg(section_id)::uuid)
  AND (sqlc.narg(subject_id)::uuid IS NULL OR lp.subject_id = sqlc.narg(subject_id)::uuid)
  AND (sqlc.narg(status)::text IS NULL OR lp.status = sqlc.narg(status)::text)
  AND lp.planned_date BETWEEN @date_from AND @date_to
  AND (sqlc.narg(teacher_id)::uuid IS NULL OR lp.created_by = sqlc.narg(teacher_id)::uuid
       OR EXISTS (SELECT 1 FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
                  WHERE ta.section_id = lp.section_id AND ta.subject_id = lp.subject_id
                    AND e.user_id = sqlc.narg(teacher_id)::uuid AND e.deleted_at IS NULL))
ORDER BY lp.planned_date, c.name, s.name, sj.name, lp.created_at
LIMIT 500;

-- name: LnCoverage :many
-- Syllabus coverage per section subject of active years: topics = units without topics under them; a topic is
-- covered once a lesson plan on it is done in that section.
SELECT s.id AS section_id, s.name AS section_name, c.id AS class_id, c.name AS class_name, c.branch_id,
       sj.id AS subject_id, sj.name AS subject_name,
       (SELECT count(*) FROM syllabus_units u
        WHERE u.class_id = c.id AND u.subject_id = sj.id AND u.academic_year_id = s.academic_year_id
          AND NOT EXISTS (SELECT 1 FROM syllabus_units ch WHERE ch.parent_id = u.id))::int AS topics,
       (SELECT count(*) FROM syllabus_units u
        WHERE u.class_id = c.id AND u.subject_id = sj.id AND u.academic_year_id = s.academic_year_id
          AND NOT EXISTS (SELECT 1 FROM syllabus_units ch WHERE ch.parent_id = u.id)
          AND EXISTS (SELECT 1 FROM lesson_plans lp WHERE lp.syllabus_unit_id = u.id AND lp.section_id = s.id
                      AND lp.status = 'done'))::int AS covered,
       (SELECT COALESCE(sum(COALESCE(u.planned_periods,
                 (SELECT sum(ch.planned_periods) FROM syllabus_units ch WHERE ch.parent_id = u.id), 0)), 0)
        FROM syllabus_units u
        WHERE u.class_id = c.id AND u.subject_id = sj.id AND u.academic_year_id = s.academic_year_id
          AND u.parent_id IS NULL)::int AS planned_periods,
       (SELECT COALESCE(sum(lp.periods), 0) FROM lesson_plans lp
        WHERE lp.section_id = s.id AND lp.subject_id = sj.id AND lp.status = 'done')::int AS done_periods,
       (SELECT count(*) FROM lesson_plans lp
        WHERE lp.section_id = s.id AND lp.subject_id = sj.id AND lp.status = 'planned' AND lp.planned_date < @today)::int AS overdue,
       (SELECT count(*) FROM lesson_plans lp
        WHERE lp.section_id = s.id AND lp.subject_id = sj.id AND lp.status = 'planned' AND lp.planned_date >= @today)::int AS upcoming,
       (SELECT COALESCE(to_char(max(lp.planned_date), 'YYYY-MM-DD'), '') FROM lesson_plans lp
        WHERE lp.section_id = s.id AND lp.subject_id = sj.id AND lp.status = 'done')::text AS last_done
FROM sections s
JOIN classes c ON c.id = s.class_id AND c.deleted_at IS NULL
JOIN academic_years y ON y.id = s.academic_year_id AND y.status = 'active'
JOIN class_subjects cs ON cs.class_id = c.id AND cs.academic_year_id = s.academic_year_id
JOIN subjects sj ON sj.id = cs.subject_id
WHERE s.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR c.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(class_id)::uuid IS NULL OR c.id = sqlc.narg(class_id)::uuid)
  AND (sqlc.narg(section_id)::uuid IS NULL OR s.id = sqlc.narg(section_id)::uuid)
  AND (sqlc.narg(subject_id)::uuid IS NULL OR sj.id = sqlc.narg(subject_id)::uuid)
  AND (sqlc.narg(user_id)::uuid IS NULL OR EXISTS (
        SELECT 1 FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
        WHERE ta.section_id = s.id AND ta.subject_id = sj.id AND e.user_id = sqlc.narg(user_id)::uuid AND e.deleted_at IS NULL))
ORDER BY c.sort, c.name, s.name, sj.name;
