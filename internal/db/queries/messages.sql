-- Messaging: teacher ↔ guardian threads (D042).

-- name: MsgStudent :one
SELECT id, branch_id, full_name FROM students WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: MsgGuardianUsers :many
-- The student's guardians who can sign in to the portal (an active membership).
SELECT DISTINCT g.user_id::uuid AS user_id, g.full_name
FROM student_guardians sg
JOIN guardians g ON g.id = sg.guardian_id AND g.deleted_at IS NULL AND g.user_id IS NOT NULL
JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id AND m.status = 'active'
WHERE sg.tenant_id = @tenant_id AND sg.student_id = @student_id;

-- name: MsgIsGuardianOf :one
SELECT EXISTS (
    SELECT 1 FROM student_guardians sg JOIN guardians g ON g.id = sg.guardian_id AND g.deleted_at IS NULL
    WHERE sg.tenant_id = @tenant_id AND sg.student_id = @student_id AND g.user_id = @user_id
)::bool;

-- name: MsgClassTeacherUsers :many
-- Class teachers (with an active membership) of the student's current sections.
SELECT DISTINCT e.user_id::uuid AS user_id, e.full_name
FROM enrollments en
JOIN sections sec ON sec.id = en.section_id
JOIN employees e ON e.id = sec.class_teacher_id AND e.deleted_at IS NULL AND e.user_id IS NOT NULL
JOIN tenant_memberships m ON m.tenant_id = e.tenant_id AND m.user_id = e.user_id AND m.status = 'active'
WHERE en.tenant_id = @tenant_id AND en.student_id = @student_id AND en.status = 'active';

-- name: MsgInsertThread :exec
INSERT INTO message_threads (id, tenant_id, branch_id, student_id, subject, created_by, last_message_at)
VALUES (@id, @tenant_id, @branch_id, @student_id, @subject, @created_by, @last_message_at);

-- name: MsgInsertParticipants :exec
INSERT INTO thread_participants (id, tenant_id, thread_id, user_id, role)
SELECT unnest(@ids::uuid[]), @tenant_id, @thread_id, unnest(@user_ids::uuid[]), unnest(@roles::text[])
ON CONFLICT (thread_id, user_id) DO NOTHING;

-- name: MsgInsertMessage :exec
INSERT INTO messages (id, tenant_id, thread_id, sender_user_id, body, created_at)
VALUES (@id, @tenant_id, @thread_id, @sender_user_id, @body, @created_at);

-- name: MsgTouchThread :exec
UPDATE message_threads SET last_message_at = @at WHERE tenant_id = @tenant_id AND id = @id;

-- name: MsgMarkRead :exec
UPDATE thread_participants SET last_read_at = @at
WHERE tenant_id = @tenant_id AND thread_id = @thread_id AND user_id = @user_id;

-- name: MsgThreadForUser :one
-- The thread when the user takes part in it.
SELECT t.id, t.branch_id, t.student_id, t.subject, t.created_by, t.last_message_at, t.created_at,
       COALESCE(s.full_name, '')::text AS student_name, p.role AS my_role, p.last_read_at
FROM message_threads t
JOIN thread_participants p ON p.thread_id = t.id AND p.user_id = @user_id
LEFT JOIN students s ON s.id = t.student_id
WHERE t.tenant_id = @tenant_id AND t.id = @id;

-- name: MsgParticipants :many
SELECT p.user_id, p.role, u.full_name
FROM thread_participants p JOIN users u ON u.id = p.user_id
WHERE p.tenant_id = @tenant_id AND p.thread_id = @thread_id
ORDER BY p.role DESC, u.full_name;

-- name: MsgMessages :many
-- Newest first; pass the oldest message seen as the cursor to page back.
SELECT m.id, m.sender_user_id, u.full_name AS sender_name, m.body, m.created_at
FROM messages m JOIN users u ON u.id = m.sender_user_id
WHERE m.tenant_id = @tenant_id AND m.thread_id = @thread_id
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL OR (m.created_at, m.id) < (sqlc.narg(cursor_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY m.created_at DESC, m.id DESC
LIMIT @lim;

-- name: MsgMyThreads :many
-- The user's threads, latest activity first, with the last message and unread count.
SELECT t.id, t.student_id, COALESCE(s.full_name, '')::text AS student_name, t.subject, t.last_message_at,
       COALESCE(lm.body, '')::text AS last_body, COALESCE(lu.full_name, '')::text AS last_sender,
       (SELECT count(*) FROM messages x WHERE x.thread_id = t.id AND x.sender_user_id <> @user_id
          AND (p.last_read_at IS NULL OR x.created_at > p.last_read_at))::int AS unread,
       COALESCE((SELECT string_agg(u.full_name, ', ' ORDER BY u.full_name) FROM thread_participants o
                 JOIN users u ON u.id = o.user_id WHERE o.thread_id = t.id AND o.user_id <> @user_id), '')::text AS others
FROM thread_participants p
JOIN message_threads t ON t.id = p.thread_id
LEFT JOIN students s ON s.id = t.student_id
LEFT JOIN LATERAL (SELECT m.body, m.sender_user_id FROM messages m WHERE m.thread_id = t.id
                   ORDER BY m.created_at DESC, m.id DESC LIMIT 1) lm ON true
LEFT JOIN users lu ON lu.id = lm.sender_user_id
WHERE p.tenant_id = @tenant_id AND p.user_id = @user_id
  AND (sqlc.narg(student_id)::uuid IS NULL OR t.student_id = sqlc.narg(student_id))
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL OR (t.last_message_at, t.id) < (sqlc.narg(cursor_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY t.last_message_at DESC, t.id DESC
LIMIT @lim;

-- name: MsgUnreadThreads :one
SELECT count(*)::bigint FROM thread_participants p
WHERE p.tenant_id = @tenant_id AND p.user_id = @user_id AND EXISTS (
    SELECT 1 FROM messages m WHERE m.thread_id = p.thread_id AND m.sender_user_id <> p.user_id
      AND (p.last_read_at IS NULL OR m.created_at > p.last_read_at));
