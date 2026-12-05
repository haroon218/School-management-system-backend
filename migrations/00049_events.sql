-- +goose Up
-- 4.10a (D068): school events (sports day, functions, trips, competitions) per branch and academic year, with student
-- and staff participants and their roles, guardian consent, a budget with spending lines, and a photo gallery.
CREATE TABLE events (
    id                     uuid PRIMARY KEY,
    tenant_id              uuid NOT NULL REFERENCES tenants(id),
    branch_id              uuid NOT NULL REFERENCES branches(id),
    academic_year_id       uuid NOT NULL REFERENCES academic_years(id),
    title                  text NOT NULL,
    type                   text NOT NULL CHECK (type IN ('sports_day','cultural','trip','competition','ceremony','meeting','other')),
    description            text,
    venue                  text,
    starts_at              timestamptz NOT NULL,
    ends_at                timestamptz NOT NULL,
    organiser_employee_id  uuid REFERENCES employees(id),
    budget_minor           bigint CHECK (budget_minor >= 0),
    requires_consent       boolean NOT NULL DEFAULT false,
    consent_note           text,
    consent_due            date,
    consent_requested_at   timestamptz,
    status                 text NOT NULL DEFAULT 'planned' CHECK (status IN ('planned','completed','cancelled')),
    created_by             uuid REFERENCES users(id),
    created_at             timestamptz NOT NULL DEFAULT now(),
    updated_at             timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_events__dates CHECK (ends_at >= starts_at)
);
CREATE INDEX ix_events__branch_starts ON events (tenant_id, branch_id, starts_at);
SELECT setup_tenant_table('events');

CREATE TABLE event_participants (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    event_id        uuid NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    student_id      uuid REFERENCES students(id),
    employee_id     uuid REFERENCES employees(id),
    role            text,
    consent_status  text CHECK (consent_status IN ('pending','given','declined')),
    consent_by      uuid REFERENCES users(id),
    consent_at      timestamptz,
    consent_note    text,
    added_by        uuid REFERENCES users(id),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_event_participants__one CHECK ((student_id IS NULL) <> (employee_id IS NULL)),
    CONSTRAINT ck_event_participants__consent CHECK (consent_status IS NULL OR student_id IS NOT NULL)
);
CREATE UNIQUE INDEX ux_event_participants__student ON event_participants (tenant_id, event_id, student_id) WHERE student_id IS NOT NULL;
CREATE UNIQUE INDEX ux_event_participants__employee ON event_participants (tenant_id, event_id, employee_id) WHERE employee_id IS NOT NULL;
CREATE INDEX ix_event_participants__student ON event_participants (tenant_id, student_id);
SELECT setup_tenant_table('event_participants');

CREATE TABLE event_expenses (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    event_id      uuid NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    description   text NOT NULL,
    amount_minor  bigint NOT NULL CHECK (amount_minor > 0),
    spent_on      date NOT NULL,
    created_by    uuid REFERENCES users(id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_event_expenses__event ON event_expenses (tenant_id, event_id);
SELECT setup_tenant_table('event_expenses');

CREATE TABLE event_photos (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    event_id    uuid NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    file_id     uuid NOT NULL REFERENCES files(id),
    caption     text,
    shared      boolean NOT NULL DEFAULT true,
    created_by  uuid REFERENCES users(id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_event_photos__file ON event_photos (tenant_id, file_id);
CREATE INDEX ix_event_photos__event ON event_photos (tenant_id, event_id);
SELECT setup_tenant_table('event_photos');

INSERT INTO permissions (code, module, description) VALUES
    ('activities.events.manage', 'activities', 'Plan school events: participants, consent, budget and photos')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'activities.events.manage'
FROM roles r
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code = 'activities.events.manage';
DELETE FROM permissions WHERE code = 'activities.events.manage';
DROP TABLE IF EXISTS event_photos, event_expenses, event_participants, events;
