-- +goose Up
-- M12 Communication (2.5, D038): notices with read receipts, the in-app inbox, per-tenant template
-- overrides and the delivery outbox (email / SMS). Messaging threads come later.

CREATE TABLE announcements (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    branch_id     uuid REFERENCES branches(id), -- NULL = every branch
    title         text NOT NULL CHECK (length(title) BETWEEN 1 AND 200),
    body          text NOT NULL CHECK (length(body) <= 20000), -- plain text; clients render line breaks
    audience      jsonb NOT NULL DEFAULT '{}',
    channels      text[] NOT NULL DEFAULT '{}' CHECK (channels <@ ARRAY['email','sms']::text[]),
    attachments   uuid[] NOT NULL DEFAULT '{}',
    requires_ack  boolean NOT NULL DEFAULT false,
    publish_at    timestamptz,
    expires_at    timestamptz,
    status        text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','scheduled','published','archived')),
    published_at  timestamptz,
    recipients    int NOT NULL DEFAULT 0,
    created_by    uuid NOT NULL REFERENCES users(id),
    updated_by    uuid REFERENCES users(id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_announcements__window CHECK (expires_at IS NULL OR publish_at IS NULL OR expires_at > publish_at)
);
CREATE INDEX ix_announcements__list ON announcements (tenant_id, created_at DESC, id DESC);
SELECT setup_tenant_table('announcements');

-- One row per recipient, written when the notice is published (the audience is snapshotted).
CREATE TABLE announcement_reads (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    announcement_id  uuid NOT NULL REFERENCES announcements(id) ON DELETE CASCADE,
    user_id          uuid NOT NULL REFERENCES users(id),
    read_at          timestamptz,
    acknowledged_at  timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_announcement_reads__pair UNIQUE (announcement_id, user_id)
);
CREATE INDEX ix_announcement_reads__user ON announcement_reads (tenant_id, user_id);
SELECT setup_tenant_table('announcement_reads');

-- Tenant overrides of the built-in templates (internal/modules/comms/templates.go).
CREATE TABLE notification_templates (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    event_key  text NOT NULL,
    channel    text NOT NULL CHECK (channel IN ('in_app','email','sms','push','whatsapp')),
    locale     text NOT NULL DEFAULT 'en',
    subject    text NOT NULL DEFAULT '',
    body       text NOT NULL,
    is_active  boolean NOT NULL DEFAULT true,
    updated_by uuid REFERENCES users(id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_notification_templates__key UNIQUE (tenant_id, event_key, channel, locale)
);
SELECT setup_tenant_table('notification_templates');

-- The in-app inbox. `ref` de-duplicates event notifications (e.g. one absence alert per student per day).
CREATE TABLE notifications (
    id         uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL REFERENCES tenants(id),
    user_id    uuid NOT NULL REFERENCES users(id),
    event_key  text NOT NULL,
    ref        text NOT NULL DEFAULT '',
    title      text NOT NULL,
    body       text NOT NULL DEFAULT '',
    link       text NOT NULL DEFAULT '',
    data       jsonb NOT NULL DEFAULT '{}',
    read_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_notifications__inbox ON notifications (tenant_id, user_id, created_at DESC, id DESC);
CREATE INDEX ix_notifications__unread ON notifications (tenant_id, user_id) WHERE read_at IS NULL;
CREATE UNIQUE INDEX ux_notifications__ref ON notifications (tenant_id, user_id, event_key, ref) WHERE ref <> '';
SELECT setup_tenant_table('notifications');

-- The outbox and delivery log for external channels; a River job sends each row.
CREATE TABLE notification_deliveries (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    event_key       text NOT NULL,
    ref             text NOT NULL DEFAULT '',
    announcement_id uuid REFERENCES announcements(id) ON DELETE SET NULL,
    channel         text NOT NULL CHECK (channel IN ('email','sms','push','whatsapp')),
    recipient       text NOT NULL,
    recipient_name  text NOT NULL DEFAULT '',
    subject         text NOT NULL DEFAULT '',
    body            text NOT NULL,
    provider        text NOT NULL DEFAULT '',
    status          text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','sent','delivered','failed')),
    provider_ref    text,
    error           text,
    attempts        int NOT NULL DEFAULT 0,
    cost_units      int NOT NULL DEFAULT 0,
    sent_at         timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_notification_deliveries__log ON notification_deliveries (tenant_id, created_at DESC, id DESC);
CREATE UNIQUE INDEX ux_notification_deliveries__ref
    ON notification_deliveries (tenant_id, event_key, ref, channel, recipient) WHERE ref <> '';
SELECT setup_tenant_table('notification_deliveries');

INSERT INTO permissions (code, module, description) VALUES
    ('comms.announcement.view', 'comms', 'View all notices and their read receipts'),
    ('comms.announcement.manage', 'comms', 'Create, publish and archive notices'),
    ('comms.template.manage', 'comms', 'Edit notification templates'),
    ('comms.delivery.view', 'comms', 'View the email/SMS delivery log')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, g.code
FROM roles r
JOIN (VALUES
    ('owner', 'comms.announcement.view'), ('owner', 'comms.announcement.manage'),
    ('owner', 'comms.template.manage'), ('owner', 'comms.delivery.view'),
    ('principal', 'comms.announcement.view'), ('principal', 'comms.announcement.manage'),
    ('principal', 'comms.template.manage'), ('principal', 'comms.delivery.view'),
    ('branch_admin', 'comms.announcement.view'), ('branch_admin', 'comms.announcement.manage'),
    ('branch_admin', 'comms.delivery.view'),
    ('class_teacher', 'comms.announcement.view')
) AS g(role_code, code) ON g.role_code = r.code
WHERE r.is_system
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'comms.%';
DELETE FROM permissions WHERE code LIKE 'comms.%';
DROP TABLE IF EXISTS notification_deliveries, notifications, notification_templates, announcement_reads, announcements;
