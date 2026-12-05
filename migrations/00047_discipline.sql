-- +goose Up
-- 4.8 (D066): discipline and behaviour. Incidents with the actions taken (warning … suspension), resolved with a
-- note; guardians are told once staff decide to (the family then sees the incident). Behaviour points are
-- merits (+) and demerits (−) a teacher gives one student or a group.
CREATE TABLE discipline_incidents (
    id                    uuid PRIMARY KEY,
    tenant_id             uuid NOT NULL REFERENCES tenants(id),
    branch_id             uuid NOT NULL REFERENCES branches(id),
    student_id            uuid NOT NULL REFERENCES students(id),
    occurred_at           timestamptz NOT NULL,
    category              text NOT NULL CHECK (category IN ('bullying','fighting','disruption','disrespect','dishonesty',
                                                            'truancy','uniform','property','devices','other')),
    severity              text NOT NULL CHECK (severity IN ('minor','moderate','major')),
    location              text,
    description           text NOT NULL,
    witnesses             text,
    status                text NOT NULL DEFAULT 'open' CHECK (status IN ('open','resolved')),
    resolution            text,
    resolved_at           timestamptz,
    resolved_by           uuid REFERENCES users(id),
    guardian_notified_at  timestamptz,
    notified_by           uuid REFERENCES users(id),
    reported_by           uuid REFERENCES users(id),
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    CHECK (status = 'open' OR resolution IS NOT NULL)
);
CREATE INDEX ix_discipline_incidents__day ON discipline_incidents (tenant_id, occurred_at DESC);
CREATE INDEX ix_discipline_incidents__student ON discipline_incidents (tenant_id, student_id, occurred_at DESC);
SELECT setup_tenant_table('discipline_incidents');

CREATE TABLE discipline_actions (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    incident_id  uuid NOT NULL REFERENCES discipline_incidents(id) ON DELETE CASCADE,
    action       text NOT NULL CHECK (action IN ('warning','detention','parent_meeting','community_service',
                                                 'suspension','other')),
    details      text,
    starts_on    date,
    ends_on      date,
    taken_by     uuid REFERENCES users(id),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CHECK (ends_on IS NULL OR (starts_on IS NOT NULL AND ends_on >= starts_on)),
    CHECK (action <> 'suspension' OR (starts_on IS NOT NULL AND ends_on IS NOT NULL))
);
CREATE INDEX ix_discipline_actions__incident ON discipline_actions (tenant_id, incident_id, created_at);
SELECT setup_tenant_table('discipline_actions');

CREATE TABLE behaviour_points (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    branch_id   uuid NOT NULL REFERENCES branches(id),
    student_id  uuid NOT NULL REFERENCES students(id),
    points      int NOT NULL CHECK (points BETWEEN -10 AND 10 AND points <> 0),
    reason      text NOT NULL,
    awarded_on  date NOT NULL,
    awarded_by  uuid REFERENCES users(id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_behaviour_points__student ON behaviour_points (tenant_id, student_id, awarded_on DESC);
CREATE INDEX ix_behaviour_points__day ON behaviour_points (tenant_id, awarded_on DESC);
SELECT setup_tenant_table('behaviour_points');

INSERT INTO permissions (code, module, description) VALUES
    ('welfare.discipline.view', 'welfare', 'See discipline incidents and the actions taken'),
    ('welfare.discipline.report', 'welfare', 'Report a discipline incident'),
    ('welfare.discipline.manage', 'welfare', 'Act on, resolve and tell guardians about discipline incidents'),
    ('welfare.behaviour.award', 'welfare', 'Give students merit and demerit points')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('welfare.discipline.view'), ('welfare.discipline.report'),
                                ('welfare.discipline.manage'), ('welfare.behaviour.award')) AS p(code)
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('welfare.discipline.report'), ('welfare.behaviour.award')) AS p(code)
WHERE r.is_system AND r.code IN ('teacher','class_teacher')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'welfare.discipline.view'
FROM roles r
WHERE r.is_system AND r.code = 'class_teacher'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code IN ('welfare.discipline.view','welfare.discipline.report',
                                                      'welfare.discipline.manage','welfare.behaviour.award');
DELETE FROM permissions WHERE code IN ('welfare.discipline.view','welfare.discipline.report',
                                      'welfare.discipline.manage','welfare.behaviour.award');
DROP TABLE IF EXISTS behaviour_points, discipline_actions, discipline_incidents;
