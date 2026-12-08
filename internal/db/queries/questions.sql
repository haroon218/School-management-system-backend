-- Question bank and question papers (E8, D101).

-- name: QbList :many
-- Questions matching the filters, with how many saved papers use each.
SELECT qn.id, qn.subject_id, s.name AS subject_name, qn.class_level_id, COALESCE(cl.name, '')::text AS class_level_name,
       qn.chapter, qn.topic, qn.type, qn.difficulty, (qn.marks * 100)::bigint AS marks_x100, qn.body, qn.options,
       qn.answer, qn.status, qn.updated_at,
       (SELECT count(*) FROM question_papers p, jsonb_array_elements(p.sections) sec
        WHERE p.tenant_id = qn.tenant_id AND sec->'question_ids' ? qn.id::text)::int AS used_in
FROM questions qn
JOIN subjects s ON s.id = qn.subject_id
LEFT JOIN class_levels cl ON cl.id = qn.class_level_id
WHERE qn.tenant_id = @tenant_id
  AND (sqlc.narg(subject_id)::uuid IS NULL OR qn.subject_id = sqlc.narg(subject_id))
  AND (sqlc.narg(class_level_id)::uuid IS NULL OR qn.class_level_id IS NULL OR qn.class_level_id = sqlc.narg(class_level_id))
  AND (@chapter::text = '' OR lower(qn.chapter) = lower(@chapter))
  AND (@type::text = '' OR qn.type = @type)
  AND (@difficulty::text = '' OR qn.difficulty = @difficulty)
  AND (@status::text = '' OR qn.status = @status)
  AND (@search::text = '' OR qn.body ILIKE '%' || @search || '%' OR qn.topic ILIKE '%' || @search || '%')
ORDER BY s.name, lower(qn.chapter), lower(qn.topic), qn.created_at
LIMIT @lim;

-- name: QbByIDs :many
SELECT qn.id, qn.subject_id, s.name AS subject_name, qn.class_level_id, COALESCE(cl.name, '')::text AS class_level_name,
       qn.chapter, qn.topic, qn.type, qn.difficulty, (qn.marks * 100)::bigint AS marks_x100, qn.body, qn.options,
       qn.answer, qn.status, qn.updated_at, 0::int AS used_in
FROM questions qn
JOIN subjects s ON s.id = qn.subject_id
LEFT JOIN class_levels cl ON cl.id = qn.class_level_id
WHERE qn.tenant_id = @tenant_id AND qn.id = ANY(@ids::uuid[]);

-- name: QbCount :one
SELECT count(*)::int AS n FROM questions WHERE tenant_id = @tenant_id;

-- name: QbDuplicate :one
SELECT EXISTS (SELECT 1 FROM questions WHERE tenant_id = @tenant_id AND subject_id = @subject_id
               AND lower(btrim(body)) = lower(btrim(@body::text)) AND id <> @id AND status = 'active')::bool;

-- name: QbUpsert :exec
INSERT INTO questions (id, tenant_id, subject_id, class_level_id, chapter, topic, type, difficulty, marks, body, options,
                       answer, status, created_by, updated_by)
VALUES (@id, @tenant_id, @subject_id, sqlc.narg(class_level_id), @chapter, @topic, @type, @difficulty,
        (@marks_x100::bigint)::numeric / 100, @body, @options, @answer, @status, @user_id, @user_id)
ON CONFLICT (id) DO UPDATE SET subject_id = EXCLUDED.subject_id, class_level_id = EXCLUDED.class_level_id,
    chapter = EXCLUDED.chapter, topic = EXCLUDED.topic, type = EXCLUDED.type, difficulty = EXCLUDED.difficulty,
    marks = EXCLUDED.marks, body = EXCLUDED.body, options = EXCLUDED.options, answer = EXCLUDED.answer,
    status = EXCLUDED.status, updated_by = EXCLUDED.updated_by, updated_at = now()
WHERE questions.tenant_id = EXCLUDED.tenant_id;

-- name: QbUsed :one
SELECT EXISTS (SELECT 1 FROM question_papers p, jsonb_array_elements(p.sections) sec
               WHERE p.tenant_id = @tenant_id AND sec->'question_ids' ? (@id::uuid)::text)::bool;

-- name: QbDelete :execrows
DELETE FROM questions WHERE tenant_id = @tenant_id AND id = @id;

-- name: QbArchive :execrows
UPDATE questions SET status = 'archived', updated_by = @user_id WHERE tenant_id = @tenant_id AND id = @id;

-- name: QbChapters :many
SELECT qn.chapter, qn.topic, qn.difficulty, count(*)::int AS n
FROM questions qn
WHERE qn.tenant_id = @tenant_id AND qn.subject_id = @subject_id AND qn.status = 'active'
  AND (sqlc.narg(class_level_id)::uuid IS NULL OR qn.class_level_id IS NULL OR qn.class_level_id = sqlc.narg(class_level_id))
GROUP BY qn.chapter, qn.topic, qn.difficulty
ORDER BY lower(qn.chapter), lower(qn.topic), qn.difficulty;

-- name: QbSubjectValid :one
SELECT EXISTS (SELECT 1 FROM subjects WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL)::bool;

-- name: QbLevelValid :one
SELECT EXISTS (SELECT 1 FROM class_levels WHERE tenant_id = @tenant_id AND id = @id)::bool;

-- name: QpList :many
SELECT p.id, p.name, p.subject_id, s.name AS subject_name, p.class_level_id, COALESCE(cl.name, '')::text AS class_level_name,
       p.duration_minutes, (p.total_marks * 100)::bigint AS total_x100, p.status, p.updated_at,
       (SELECT COALESCE(sum(jsonb_array_length(sec->'question_ids')), 0) FROM jsonb_array_elements(p.sections) sec)::int AS questions
FROM question_papers p
JOIN subjects s ON s.id = p.subject_id
LEFT JOIN class_levels cl ON cl.id = p.class_level_id
WHERE p.tenant_id = @tenant_id
  AND (sqlc.narg(subject_id)::uuid IS NULL OR p.subject_id = sqlc.narg(subject_id))
ORDER BY p.updated_at DESC
LIMIT 300;

-- name: QpGet :one
SELECT p.id, p.name, p.subject_id, s.name AS subject_name, p.class_level_id, COALESCE(cl.name, '')::text AS class_level_name,
       p.duration_minutes, p.instructions, p.sections, p.blueprint, (p.total_marks * 100)::bigint AS total_x100,
       p.status, p.snapshot, p.updated_at
FROM question_papers p
JOIN subjects s ON s.id = p.subject_id
LEFT JOIN class_levels cl ON cl.id = p.class_level_id
WHERE p.tenant_id = @tenant_id AND p.id = @id;

-- name: QpCount :one
SELECT count(*)::int AS n FROM question_papers WHERE tenant_id = @tenant_id;

-- name: QpUpsert :exec
INSERT INTO question_papers (id, tenant_id, name, subject_id, class_level_id, duration_minutes, instructions, sections,
                             blueprint, total_marks, status, snapshot, created_by, updated_by)
VALUES (@id, @tenant_id, @name, @subject_id, sqlc.narg(class_level_id), @duration_minutes, @instructions, @sections,
        @blueprint, (@total_x100::bigint)::numeric / 100, @status, sqlc.narg(snapshot)::jsonb, @user_id, @user_id)
ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, subject_id = EXCLUDED.subject_id,
    class_level_id = EXCLUDED.class_level_id, duration_minutes = EXCLUDED.duration_minutes,
    instructions = EXCLUDED.instructions, sections = EXCLUDED.sections, blueprint = EXCLUDED.blueprint,
    total_marks = EXCLUDED.total_marks, status = EXCLUDED.status, snapshot = EXCLUDED.snapshot, updated_by = EXCLUDED.updated_by,
    updated_at = now()
WHERE question_papers.tenant_id = EXCLUDED.tenant_id;

-- name: QpDelete :execrows
DELETE FROM question_papers WHERE tenant_id = @tenant_id AND id = @id;

-- name: QpSchoolName :one
SELECT name FROM tenants WHERE id = @tenant_id;
