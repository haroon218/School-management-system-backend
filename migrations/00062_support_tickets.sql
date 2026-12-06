-- +goose Up
-- 5.11 Support tickets (M00, D087): a school asks Campus OS for help and both sides reply in a thread.
-- Tickets are the school's data (RLS); the console reads them across schools through a view (as D080).

CREATE SEQUENCE support_ticket_number_seq START 1001;

CREATE TABLE support_tickets (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    number          bigint NOT NULL DEFAULT nextval('support_ticket_number_seq') UNIQUE,
    subject         text NOT NULL CHECK (length(subject) BETWEEN 1 AND 150),
    category        text NOT NULL CHECK (category IN ('question', 'problem', 'billing', 'data', 'idea')),
    priority        text NOT NULL DEFAULT 'normal' CHECK (priority IN ('normal', 'urgent')),
    status          text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'answered', 'resolved')),
    opened_by       uuid NOT NULL REFERENCES users(id),
    assigned_to     uuid REFERENCES users(id),
    school_unread   boolean NOT NULL DEFAULT false,
    platform_unread boolean NOT NULL DEFAULT true,
    last_message_at timestamptz NOT NULL,
    resolved_at     timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_support_tickets__tenant ON support_tickets (tenant_id, last_message_at DESC);
CREATE INDEX ix_support_tickets__status ON support_tickets (status, last_message_at DESC);
SELECT setup_tenant_table('support_tickets');

CREATE TABLE support_ticket_messages (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    ticket_id     uuid NOT NULL REFERENCES support_tickets(id),
    author_id     uuid NOT NULL REFERENCES users(id),
    from_platform boolean NOT NULL,
    body          text NOT NULL CHECK (length(body) BETWEEN 1 AND 5000),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_support_ticket_messages__ticket ON support_ticket_messages (ticket_id, created_at);
SELECT setup_tenant_table('support_ticket_messages');

-- Every school's tickets for the console's inbox (no message bodies: those are read in the school's
-- transaction). Reads with the owner's rights, which RLS doesn't bind.
CREATE VIEW platform_support_tickets AS
SELECT t.id, t.tenant_id, t.number, t.subject, t.category, t.priority, t.status, t.platform_unread,
       t.last_message_at, t.resolved_at, t.created_at,
       tn.name AS school_name, tn.slug AS school_slug,
       o.full_name AS opened_by_name, a.full_name AS assignee_name, t.assigned_to,
       (SELECT count(*) FROM support_ticket_messages m WHERE m.ticket_id = t.id) AS messages
FROM support_tickets t
JOIN tenants tn ON tn.id = t.tenant_id
JOIN users o ON o.id = t.opened_by
LEFT JOIN users a ON a.id = t.assigned_to;

INSERT INTO permissions (code, module, description) VALUES
    ('platform.announcement.manage', 'platform', 'Post announcements to every school'),
    ('school.support.contact', 'school', 'Contact Campus OS support and see the school''s tickets'),
    ('platform.support.manage', 'platform', 'Answer support tickets from every school')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'school.support.contact' FROM roles r
WHERE r.is_system AND r.code IN ('owner', 'principal', 'branch_admin')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code = 'school.support.contact';
DELETE FROM permissions WHERE code IN ('school.support.contact', 'platform.support.manage');
DROP VIEW IF EXISTS platform_support_tickets;
DROP TABLE IF EXISTS support_ticket_messages;
DROP TABLE IF EXISTS support_tickets;
DROP SEQUENCE IF EXISTS support_ticket_number_seq;
