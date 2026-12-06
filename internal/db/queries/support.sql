-- 5.11 Support tickets (D087). School-side queries run in the school's tenant transaction.

-- name: InsertSupportTicket :one
INSERT INTO support_tickets (id, tenant_id, subject, category, priority, opened_by, last_message_at)
VALUES (@id, @tenant_id, @subject, @category, @priority, @opened_by, @last_message_at)
RETURNING number;

-- name: InsertSupportMessage :exec
INSERT INTO support_ticket_messages (id, tenant_id, ticket_id, author_id, from_platform, body)
VALUES (@id, @tenant_id, @ticket_id, @author_id, @from_platform, @body);

-- name: SchoolSupportTickets :many
SELECT t.id, t.number, t.subject, t.category, t.priority, t.status, t.school_unread, t.last_message_at,
       t.created_at, t.resolved_at, o.full_name AS opened_by_name,
       (SELECT count(*) FROM support_ticket_messages m WHERE m.ticket_id = t.id) AS messages
FROM support_tickets t
JOIN users o ON o.id = t.opened_by
WHERE t.tenant_id = @tenant_id
ORDER BY (t.status = 'resolved'), t.last_message_at DESC;

-- name: SupportTicket :one
SELECT t.id, t.tenant_id, t.number, t.subject, t.category, t.priority, t.status, t.school_unread,
       t.platform_unread, t.last_message_at, t.created_at, t.resolved_at, t.assigned_to,
       o.full_name AS opened_by_name, a.full_name AS assignee_name
FROM support_tickets t
JOIN users o ON o.id = t.opened_by
LEFT JOIN users a ON a.id = t.assigned_to
WHERE t.id = @id AND t.tenant_id = @tenant_id;

-- name: SupportTicketStatusForUpdate :one
SELECT status, assigned_to FROM support_tickets WHERE id = @id AND tenant_id = @tenant_id FOR UPDATE;

-- name: SupportMessages :many
SELECT m.id, m.from_platform, m.body, m.created_at, u.full_name AS author_name
FROM support_ticket_messages m
JOIN users u ON u.id = m.author_id
WHERE m.ticket_id = @ticket_id AND m.tenant_id = @tenant_id
ORDER BY m.created_at, m.id;

-- name: UpdateSupportTicketAfterMessage :exec
UPDATE support_tickets
SET status = @status, school_unread = @school_unread, platform_unread = @platform_unread,
    last_message_at = @last_message_at, resolved_at = @resolved_at, assigned_to = @assigned_to
WHERE id = @id AND tenant_id = @tenant_id;

-- name: SetSupportTicketStatus :exec
UPDATE support_tickets SET status = @status, resolved_at = @resolved_at
WHERE id = @id AND tenant_id = @tenant_id;

-- name: MarkSupportTicketReadBySchool :exec
UPDATE support_tickets SET school_unread = false WHERE id = @id AND tenant_id = @tenant_id AND school_unread;

-- name: MarkSupportTicketReadByPlatform :exec
UPDATE support_tickets SET platform_unread = false WHERE id = @id AND tenant_id = @tenant_id AND platform_unread;

-- name: TriageSupportTicket :exec
UPDATE support_tickets SET priority = @priority, assigned_to = @assigned_to
WHERE id = @id AND tenant_id = @tenant_id;

-- Console (view over every school; D080 style) ─────────────────────────────────────────────────────

-- name: PlatformSupportTickets :many
SELECT id, tenant_id, number, subject, category, priority, status, platform_unread, last_message_at,
       resolved_at, created_at, school_name, school_slug, opened_by_name, assignee_name, assigned_to, messages
FROM platform_support_tickets
ORDER BY (status = 'resolved'), (status = 'answered'), (priority = 'urgent') DESC, last_message_at DESC;

-- name: PlatformSupportTicketSchool :one
SELECT tenant_id, school_name, school_slug FROM platform_support_tickets WHERE id = @id;

-- name: SupportAgents :many
SELECT u.id, u.full_name, pa.role FROM platform_admins pa JOIN users u ON u.id = pa.user_id
WHERE u.deleted_at IS NULL ORDER BY u.full_name;

-- name: IsSupportAgent :one
SELECT EXISTS (SELECT 1 FROM platform_admins WHERE user_id = @user_id);
