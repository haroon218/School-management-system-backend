-- +goose Up
-- 4.10b (D069): student achievements (shown on the profile, the family portal and report cards) and house points.
CREATE TABLE achievements (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    student_id        uuid NOT NULL REFERENCES students(id),
    academic_year_id  uuid NOT NULL REFERENCES academic_years(id),
    title             text NOT NULL,
    category          text NOT NULL CHECK (category IN ('academic','sports','arts','leadership','community','other')),
    level             text NOT NULL CHECK (level IN ('school','inter_school','district','provincial','national','international')),
    position          text,
    achieved_on       date NOT NULL,
    event_id          uuid REFERENCES events(id),
    description       text,
    show_on_report    boolean NOT NULL DEFAULT true,
    created_by        uuid REFERENCES users(id),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_achievements__student ON achievements (tenant_id, student_id, achieved_on DESC);
CREATE INDEX ix_achievements__year ON achievements (tenant_id, academic_year_id);
SELECT setup_tenant_table('achievements');

CREATE TABLE house_points (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    house_id          uuid NOT NULL REFERENCES houses(id),
    academic_year_id  uuid NOT NULL REFERENCES academic_years(id),
    points            int NOT NULL CHECK (points <> 0 AND points BETWEEN -1000 AND 1000),
    reason            text NOT NULL,
    awarded_on        date NOT NULL,
    student_id        uuid REFERENCES students(id),
    event_id          uuid REFERENCES events(id),
    awarded_by        uuid REFERENCES users(id),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_house_points__year ON house_points (tenant_id, academic_year_id, house_id);
SELECT setup_tenant_table('house_points');

INSERT INTO permissions (code, module, description) VALUES
    ('activities.achievements.manage', 'activities', 'Record student achievements and competition results'),
    ('activities.houses.award', 'activities', 'Give and take back house points')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('activities.achievements.manage'), ('activities.houses.award')) AS p(code)
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin','class_teacher')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'activities.houses.award'
FROM roles r
WHERE r.is_system AND r.code = 'teacher'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code IN ('activities.achievements.manage','activities.houses.award');
DELETE FROM permissions WHERE code IN ('activities.achievements.manage','activities.houses.award');
DROP TABLE IF EXISTS house_points, achievements;
