-- +goose Up
-- 4.7 (D065): student health. One medical profile per student (allergies and conditions drive an alert on the
-- profile), vaccinations, and infirmary visits with what was done and how the visit ended.

CREATE TABLE medical_profiles (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    student_id       uuid NOT NULL REFERENCES students(id),
    allergies        text[] NOT NULL DEFAULT '{}',
    conditions       text[] NOT NULL DEFAULT '{}',
    medications      text,
    dietary_notes    text,
    doctor_name      text,
    doctor_phone     text,
    emergency_notes  text,
    updated_by       uuid REFERENCES users(id),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_medical_profiles__student ON medical_profiles (tenant_id, student_id);
SELECT setup_tenant_table('medical_profiles');

CREATE TABLE vaccinations (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    student_id   uuid NOT NULL REFERENCES students(id),
    vaccine      text NOT NULL,
    dose         text NOT NULL DEFAULT '',
    given_on     date NOT NULL,
    notes        text,
    recorded_by  uuid REFERENCES users(id),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_vaccinations__dose ON vaccinations (tenant_id, student_id, lower(vaccine), lower(dose));
SELECT setup_tenant_table('vaccinations');

CREATE TABLE infirmary_visits (
    id                 uuid PRIMARY KEY,
    tenant_id          uuid NOT NULL REFERENCES tenants(id),
    branch_id          uuid NOT NULL REFERENCES branches(id),
    student_id         uuid NOT NULL REFERENCES students(id),
    visited_at         timestamptz NOT NULL,
    complaint          text NOT NULL,
    temperature_dc     int CHECK (temperature_dc BETWEEN 300 AND 450),
    treatment          text,
    medication_given   text,
    outcome            text NOT NULL DEFAULT 'returned_to_class'
                       CHECK (outcome IN ('returned_to_class','rested','sent_home','referred')),
    guardian_informed  boolean NOT NULL DEFAULT false,
    notes              text,
    attended_by        uuid REFERENCES users(id),
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_infirmary_visits__day ON infirmary_visits (tenant_id, visited_at DESC);
CREATE INDEX ix_infirmary_visits__student ON infirmary_visits (tenant_id, student_id, visited_at DESC);
SELECT setup_tenant_table('infirmary_visits');

INSERT INTO permissions (code, module, description) VALUES
    ('welfare.health.view', 'welfare', 'See students'' medical profiles, vaccinations and infirmary visits'),
    ('welfare.health.manage', 'welfare', 'Edit medical profiles and vaccination records'),
    ('welfare.infirmary.record', 'welfare', 'Record infirmary visits')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('welfare.health.view'), ('welfare.health.manage'), ('welfare.infirmary.record')) AS p(code)
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'welfare.health.view'
FROM roles r
WHERE r.is_system AND r.code = 'class_teacher'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code IN ('welfare.health.view','welfare.health.manage','welfare.infirmary.record');
DELETE FROM permissions WHERE code IN ('welfare.health.view','welfare.health.manage','welfare.infirmary.record');
DROP TABLE IF EXISTS infirmary_visits, vaccinations, medical_profiles;
