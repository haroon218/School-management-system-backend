-- +goose Up
-- Teacher ↔ guardian conversations about a student (D042).
CREATE TABLE message_threads (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid NOT NULL REFERENCES branches(id),
    student_id       uuid REFERENCES students(id),
    subject          text NOT NULL DEFAULT '' CHECK (length(subject) <= 200),
    created_by       uuid NOT NULL REFERENCES users(id),
    last_message_at  timestamptz NOT NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_message_threads__student ON message_threads (tenant_id, student_id);
SELECT setup_tenant_table('message_threads');

CREATE TABLE thread_participants (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    thread_id     uuid NOT NULL REFERENCES message_threads(id) ON DELETE CASCADE,
    user_id       uuid NOT NULL REFERENCES users(id),
    role          text NOT NULL CHECK (role IN ('staff','guardian')),
    last_read_at  timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_thread_participants__pair UNIQUE (thread_id, user_id)
);
CREATE INDEX ix_thread_participants__user ON thread_participants (tenant_id, user_id);
SELECT setup_tenant_table('thread_participants');

CREATE TABLE messages (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    thread_id       uuid NOT NULL REFERENCES message_threads(id) ON DELETE CASCADE,
    sender_user_id  uuid NOT NULL REFERENCES users(id),
    body            text NOT NULL CHECK (length(body) BETWEEN 1 AND 4000),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_messages__thread ON messages (thread_id, created_at DESC, id DESC);
SELECT setup_tenant_table('messages');

INSERT INTO permissions (code, module, description) VALUES
    ('comms.message.send', 'comms', 'Start conversations with a student''s guardians')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'comms.message.send'
FROM roles r
WHERE r.is_system AND r.code IN ('owner', 'principal', 'branch_admin', 'teacher', 'class_teacher', 'receptionist')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code = 'comms.message.send';
DELETE FROM permissions WHERE code = 'comms.message.send';
DROP TABLE IF EXISTS messages, thread_participants, message_threads;
