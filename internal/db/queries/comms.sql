-- M12 Communication (2.5, D038)

-- name: CommTenant :one
SELECT name, timezone FROM tenants WHERE id = @tenant_id;

-- name: CommFilesExist :one
SELECT count(*) FROM files
WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]) AND deleted_at IS NULL
  AND owner_type = 'announcement' AND status = 'ready';

-- name: CommFileKey :one
SELECT bucket_key, file_name FROM files WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL AND status = 'ready';

-- name: CommFiles :many
SELECT id, file_name, mime, size_bytes FROM files
WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]) AND deleted_at IS NULL;

-- ── Announcements ──

-- name: CommInsertAnnouncement :exec
INSERT INTO announcements (id, tenant_id, branch_id, title, body, audience, channels, attachments, requires_ack,
                           publish_at, expires_at, status, created_by)
VALUES (@id, @tenant_id, sqlc.narg(branch_id), @title, @body, @audience, @channels::text[], @attachments::uuid[],
        @requires_ack, sqlc.narg(publish_at), sqlc.narg(expires_at), 'draft', @created_by);

-- name: CommUpdateAnnouncement :execrows
UPDATE announcements
SET branch_id = sqlc.narg(branch_id), title = @title, body = @body, audience = @audience, channels = @channels::text[],
    attachments = @attachments::uuid[], requires_ack = @requires_ack, publish_at = sqlc.narg(publish_at),
    expires_at = sqlc.narg(expires_at), status = 'draft', updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id AND status IN ('draft', 'scheduled');

-- name: CommGetAnnouncement :one
SELECT a.id, a.branch_id, b.name AS branch_name, a.title, a.body, a.audience, a.channels, a.attachments,
       a.requires_ack, a.publish_at, a.expires_at, a.status, a.published_at, a.recipients, a.created_by,
       u.full_name AS created_by_name, a.created_at, a.updated_at,
       (SELECT count(*) FROM announcement_reads r WHERE r.announcement_id = a.id) AS readers,
       (SELECT count(*) FROM announcement_reads r WHERE r.announcement_id = a.id AND r.read_at IS NOT NULL) AS read_count,
       (SELECT count(*) FROM announcement_reads r WHERE r.announcement_id = a.id AND r.acknowledged_at IS NOT NULL) AS ack_count
FROM announcements a
LEFT JOIN branches b ON b.id = a.branch_id
JOIN users u ON u.id = a.created_by
WHERE a.tenant_id = @tenant_id AND a.id = @id;

-- name: CommLockAnnouncement :one
SELECT id, branch_id, status, publish_at FROM announcements WHERE tenant_id = @tenant_id AND id = @id FOR UPDATE;

-- name: CommListAnnouncements :many
SELECT a.id, a.branch_id, b.name AS branch_name, a.title, a.status, a.requires_ack, a.channels, a.publish_at,
       a.expires_at, a.published_at, a.recipients, u.full_name AS created_by_name, a.created_at,
       (SELECT count(*) FROM announcement_reads r WHERE r.announcement_id = a.id) AS readers,
       (SELECT count(*) FROM announcement_reads r WHERE r.announcement_id = a.id AND r.read_at IS NOT NULL) AS read_count,
       (SELECT count(*) FROM announcement_reads r WHERE r.announcement_id = a.id AND r.acknowledged_at IS NOT NULL) AS ack_count
FROM announcements a
LEFT JOIN branches b ON b.id = a.branch_id
JOIN users u ON u.id = a.created_by
WHERE a.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR a.branch_id IS NULL OR a.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR a.branch_id IS NULL OR a.branch_id = sqlc.narg(branch_id))
  AND (sqlc.narg(status)::text IS NULL OR a.status = sqlc.narg(status))
  AND (sqlc.narg(q)::text IS NULL OR a.title ILIKE '%' || sqlc.narg(q) || '%')
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL OR (a.created_at, a.id) < (sqlc.narg(cursor_ts)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY a.created_at DESC, a.id DESC
LIMIT @lim;

-- name: CommSetAnnouncementStatus :exec
UPDATE announcements
SET status = @status, published_at = sqlc.narg(published_at), recipients = @recipients, publish_at = sqlc.narg(publish_at),
    updated_by = sqlc.narg(updated_by)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: CommDeleteAnnouncement :execrows
DELETE FROM announcements WHERE tenant_id = @tenant_id AND id = @id AND status IN ('draft', 'scheduled');

-- name: CommAudience :many
-- Everyone a notice reaches: staff (by "all staff" or role) and guardians of students currently enrolled
-- in the chosen classes / sections (or all), plus named users. user_id is NULL for guardians without a
-- portal account (user_id = uuid.Nil); they are still reached by email / SMS.
WITH yr AS (
    SELECT y.id FROM academic_years y
    WHERE y.tenant_id = @tenant_id AND y.status = 'active'
      AND (sqlc.narg(branch_id)::uuid IS NULL OR y.branch_id = sqlc.narg(branch_id))
), studs AS (
    SELECT DISTINCT e.student_id FROM enrollments e
    WHERE e.tenant_id = @tenant_id AND e.status = 'active' AND e.academic_year_id IN (SELECT id FROM yr)
      AND (@all_guardians::bool OR e.class_id = ANY(@class_ids::uuid[]) OR e.section_id = ANY(@section_ids::uuid[]))
), staff AS (
    SELECT DISTINCT m.user_id FROM tenant_memberships m
    JOIN user_roles ur ON ur.membership_id = m.id
    WHERE m.tenant_id = @tenant_id AND m.status = 'active'
      AND (sqlc.narg(branch_id)::uuid IS NULL OR ur.branch_id IS NULL OR ur.branch_id = sqlc.narg(branch_id))
      AND ((@all_staff::bool AND m.user_type IN ('owner', 'staff')) OR ur.role_id = ANY(@role_ids::uuid[]))
    UNION
    SELECT m.user_id FROM tenant_memberships m
    WHERE m.tenant_id = @tenant_id AND m.status = 'active' AND m.user_id = ANY(@user_ids::uuid[])
)
SELECT u.id AS user_id, u.full_name, COALESCE(u.email::text, '')::text AS email, COALESCE(u.phone, '')::text AS phone
FROM staff s JOIN users u ON u.id = s.user_id AND u.deleted_at IS NULL AND u.status = 'active'
UNION ALL
SELECT DISTINCT ON (g.id)
       COALESCE(CASE WHEN m.id IS NOT NULL THEN g.user_id END, '00000000-0000-0000-0000-000000000000')::uuid AS user_id,
       g.full_name, COALESCE(g.email::text, '')::text AS email, g.phone::text AS phone
FROM student_guardians sg
JOIN guardians g ON g.id = sg.guardian_id AND g.deleted_at IS NULL
LEFT JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id AND m.status = 'active'
WHERE sg.tenant_id = @tenant_id AND sg.student_id IN (SELECT student_id FROM studs)
  AND (g.user_id IS NULL OR g.user_id <> ALL (SELECT user_id FROM staff));

-- name: CommInsertReads :exec
INSERT INTO announcement_reads (id, tenant_id, announcement_id, user_id)
SELECT u.id, @tenant_id, @announcement_id, u.user_id
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@user_ids::uuid[]) AS user_id) AS u
ON CONFLICT (announcement_id, user_id) DO NOTHING;

-- name: CommReceipts :many
SELECT r.user_id, u.full_name, m.user_type, r.read_at, r.acknowledged_at
FROM announcement_reads r
JOIN users u ON u.id = r.user_id
LEFT JOIN tenant_memberships m ON m.tenant_id = r.tenant_id AND m.user_id = r.user_id
WHERE r.tenant_id = @tenant_id AND r.announcement_id = @announcement_id
  AND (@pending_only::bool = false OR r.read_at IS NULL OR (@requires_ack::bool AND r.acknowledged_at IS NULL))
ORDER BY (r.read_at IS NULL) DESC, u.full_name, r.user_id;

-- name: CommFeed :many
SELECT a.id, a.title, a.body, a.attachments, a.requires_ack, a.published_at, a.expires_at,
       u.full_name AS created_by_name, r.read_at, r.acknowledged_at
FROM announcement_reads r
JOIN announcements a ON a.id = r.announcement_id
JOIN users u ON u.id = a.created_by
WHERE r.tenant_id = @tenant_id AND r.user_id = @user_id AND a.status = 'published'
  AND (a.expires_at IS NULL OR a.expires_at > @now)
  AND (@unread_only::bool = false OR r.read_at IS NULL OR (a.requires_ack AND r.acknowledged_at IS NULL))
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL OR (a.published_at, a.id) < (sqlc.narg(cursor_ts)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY a.published_at DESC, a.id DESC
LIMIT @lim;

-- name: CommFeedItem :one
SELECT a.id, a.title, a.body, a.attachments, a.requires_ack, a.published_at, a.expires_at,
       u.full_name AS created_by_name, r.read_at, r.acknowledged_at
FROM announcement_reads r
JOIN announcements a ON a.id = r.announcement_id
JOIN users u ON u.id = a.created_by
WHERE r.tenant_id = @tenant_id AND r.user_id = @user_id AND a.id = @id AND a.status IN ('published', 'archived');

-- name: CommMarkRead :exec
UPDATE announcement_reads SET read_at = COALESCE(read_at, @now),
    acknowledged_at = CASE WHEN @ack::bool THEN COALESCE(acknowledged_at, @now) ELSE acknowledged_at END
WHERE tenant_id = @tenant_id AND announcement_id = @announcement_id AND user_id = @user_id;

-- ── Templates ──

-- name: CommTemplates :many
SELECT event_key, channel, locale, subject, body, is_active, updated_at
FROM notification_templates WHERE tenant_id = @tenant_id
ORDER BY event_key, channel, locale;

-- name: CommUpsertTemplate :exec
INSERT INTO notification_templates (id, tenant_id, event_key, channel, locale, subject, body, is_active, updated_by)
VALUES (@id, @tenant_id, @event_key, @channel, @locale, @subject, @body, @is_active, @updated_by)
ON CONFLICT (tenant_id, event_key, channel, locale)
DO UPDATE SET subject = EXCLUDED.subject, body = EXCLUDED.body, is_active = EXCLUDED.is_active, updated_by = EXCLUDED.updated_by;

-- name: CommDeleteTemplate :execrows
DELETE FROM notification_templates
WHERE tenant_id = @tenant_id AND event_key = @event_key AND channel = @channel AND locale = @locale;

-- ── In-app inbox ──

-- name: CommInsertNotifications :many
INSERT INTO notifications (id, tenant_id, user_id, event_key, ref, title, body, link, data)
SELECT n.id, @tenant_id, n.user_id, @event_key, n.ref, n.title, n.body, n.link, n.data
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@user_ids::uuid[]) AS user_id, unnest(@refs::text[]) AS ref,
             unnest(@titles::text[]) AS title, unnest(@bodies::text[]) AS body, unnest(@links::text[]) AS link,
             unnest(@datas::jsonb[]) AS data) AS n
ON CONFLICT (tenant_id, user_id, event_key, ref) WHERE ref <> '' DO NOTHING
RETURNING id;

-- name: CommInbox :many
SELECT id, event_key, title, body, link, data, read_at, created_at
FROM notifications
WHERE tenant_id = @tenant_id AND user_id = @user_id
  AND (@unread_only::bool = false OR read_at IS NULL)
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL OR (created_at, id) < (sqlc.narg(cursor_ts)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT @lim;

-- name: CommUnreadCounts :one
SELECT (SELECT count(*) FROM notifications n WHERE n.tenant_id = @tenant_id AND n.user_id = @user_id AND n.read_at IS NULL) AS notifications,
       (SELECT count(*) FROM announcement_reads r JOIN announcements a ON a.id = r.announcement_id
        WHERE r.tenant_id = @tenant_id AND r.user_id = @user_id AND a.status = 'published'
          AND (a.expires_at IS NULL OR a.expires_at > @now)
          AND (r.read_at IS NULL OR (a.requires_ack AND r.acknowledged_at IS NULL))) AS announcements;

-- name: CommReadNotification :execrows
UPDATE notifications SET read_at = COALESCE(read_at, @now)
WHERE tenant_id = @tenant_id AND user_id = @user_id AND id = @id;

-- name: CommReadAllNotifications :execrows
UPDATE notifications SET read_at = @now
WHERE tenant_id = @tenant_id AND user_id = @user_id AND read_at IS NULL;

-- ── Outbox ──

-- name: CommInsertDeliveries :many
INSERT INTO notification_deliveries (id, tenant_id, event_key, ref, announcement_id, channel, recipient, recipient_name,
                                     subject, body, provider)
SELECT d.id, @tenant_id, @event_key, d.ref, sqlc.narg(announcement_id), d.channel, d.recipient, d.recipient_name,
       d.subject, d.body, d.provider
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@refs::text[]) AS ref, unnest(@channels::text[]) AS channel,
             unnest(@recipients::text[]) AS recipient, unnest(@names::text[]) AS recipient_name,
             unnest(@subjects::text[]) AS subject, unnest(@bodies::text[]) AS body,
             unnest(@providers::text[]) AS provider) AS d
ON CONFLICT (tenant_id, event_key, ref, channel, recipient) WHERE ref <> '' DO NOTHING
RETURNING id;

-- name: CommGetDelivery :one
SELECT id, channel, recipient, subject, body, status, attempts
FROM notification_deliveries WHERE tenant_id = @tenant_id AND id = @id FOR UPDATE;

-- name: CommFinishDelivery :exec
UPDATE notification_deliveries
SET status = @status, provider = @provider, provider_ref = sqlc.narg(provider_ref), error = sqlc.narg(error),
    attempts = attempts + 1, cost_units = @cost_units, sent_at = sqlc.narg(sent_at)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: CommDeliveries :many
SELECT id, event_key, announcement_id, channel, recipient, recipient_name, subject, status, provider, error,
       attempts, cost_units, sent_at, created_at
FROM notification_deliveries
WHERE tenant_id = @tenant_id
  AND (sqlc.narg(channel)::text IS NULL OR channel = sqlc.narg(channel))
  AND (sqlc.narg(status)::text IS NULL OR status = sqlc.narg(status))
  AND (sqlc.narg(event_key)::text IS NULL OR event_key = sqlc.narg(event_key))
  AND (sqlc.narg(announcement_id)::uuid IS NULL OR announcement_id = sqlc.narg(announcement_id))
  AND (sqlc.narg(q)::text IS NULL OR recipient ILIKE '%' || sqlc.narg(q) || '%' OR recipient_name ILIKE '%' || sqlc.narg(q) || '%')
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL OR (created_at, id) < (sqlc.narg(cursor_ts)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY created_at DESC, id DESC
LIMIT @lim;

-- name: CommDeliveryStats :many
SELECT channel, status, count(*) AS n, COALESCE(sum(cost_units), 0)::bigint AS units
FROM notification_deliveries
WHERE tenant_id = @tenant_id AND created_at >= @since
GROUP BY channel, status;

-- ── Event recipients ──

-- name: CommGuardiansOf :many
-- Every guardian of the students; user_id = uuid.Nil unless they have an active portal account.
SELECT sg.student_id, s.full_name AS student_name, g.id AS guardian_id, g.full_name,
       COALESCE(g.email::text, '')::text AS email, g.phone::text AS phone,
       COALESCE(CASE WHEN m.id IS NOT NULL THEN g.user_id END, '00000000-0000-0000-0000-000000000000')::uuid AS user_id
FROM student_guardians sg
JOIN students s ON s.id = sg.student_id
JOIN guardians g ON g.id = sg.guardian_id AND g.deleted_at IS NULL
LEFT JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id AND m.status = 'active'
WHERE sg.tenant_id = @tenant_id AND sg.student_id = ANY(@student_ids::uuid[])
ORDER BY sg.student_id, sg.is_primary_contact DESC, g.full_name;

-- name: CommLookupRoles :many
SELECT id, name, code FROM roles WHERE tenant_id = @tenant_id AND code NOT IN ('parent', 'student') ORDER BY is_system DESC, name;

-- name: CommLookupSections :many
-- Sections of the active year (of one branch, or every branch when branch_id is NULL).
SELECT s.id, s.name, c.id AS class_id, c.name AS class_name, b.name AS branch_name
FROM sections s
JOIN classes c ON c.id = s.class_id AND c.deleted_at IS NULL
JOIN branches b ON b.id = c.branch_id
JOIN academic_years y ON y.id = s.academic_year_id AND y.status = 'active'
WHERE s.tenant_id = @tenant_id AND (sqlc.narg(branch_id)::uuid IS NULL OR c.branch_id = sqlc.narg(branch_id))
ORDER BY b.name, c.sort, c.name, s.name;
