-- +goose Up
-- M05 Admissions (2.6, D039): enquiries with follow-ups, the online application form per branch,
-- applications with entrance tests and decisions, and enrolment into Students.

CREATE TABLE admission_enquiries (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    branch_id       uuid NOT NULL REFERENCES branches(id),
    academic_year_id uuid REFERENCES academic_years(id),
    class_id        uuid REFERENCES classes(id),
    student_name    text NOT NULL CHECK (length(student_name) BETWEEN 1 AND 120),
    dob             date,
    gender          text CHECK (gender IN ('male','female','other')),
    guardian_name   text NOT NULL CHECK (length(guardian_name) BETWEEN 1 AND 120),
    phone           text NOT NULL CHECK (length(phone) BETWEEN 5 AND 30),
    email           text,
    source          text NOT NULL DEFAULT 'walk_in'
                    CHECK (source IN ('walk_in','phone','website','referral','social','ad','other')),
    status          text NOT NULL DEFAULT 'new' CHECK (status IN ('new','contacted','visited','applied','lost')),
    lost_reason     text,
    assigned_to     uuid REFERENCES users(id),
    next_follow_up  date,
    last_contact_at timestamptz, -- latest follow-up
    notes           text CHECK (length(notes) <= 4000),
    application_id  uuid,
    created_by      uuid REFERENCES users(id),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
SELECT setup_tenant_table('admission_enquiries');
CREATE INDEX ix_admission_enquiries__list ON admission_enquiries (tenant_id, branch_id, created_at DESC, id DESC);
CREATE INDEX ix_admission_enquiries__follow_up ON admission_enquiries (tenant_id, next_follow_up)
    WHERE status IN ('new','contacted','visited');
CREATE INDEX ix_admission_enquiries__phone ON admission_enquiries (tenant_id, phone);

CREATE TABLE enquiry_followups (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    enquiry_id      uuid NOT NULL REFERENCES admission_enquiries(id) ON DELETE CASCADE,
    at              timestamptz NOT NULL,
    mode            text NOT NULL CHECK (mode IN ('call','visit','sms','email','whatsapp','other')),
    note            text NOT NULL CHECK (length(note) BETWEEN 1 AND 2000),
    by_user_id      uuid REFERENCES users(id),
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
SELECT setup_tenant_table('enquiry_followups');
CREATE INDEX ix_enquiry_followups__enquiry ON enquiry_followups (enquiry_id, at DESC);

-- One online form per branch; applications go to its academic year.
CREATE TABLE admission_form_configs (
    id                    uuid PRIMARY KEY,
    tenant_id             uuid NOT NULL REFERENCES tenants(id),
    branch_id             uuid NOT NULL REFERENCES branches(id),
    academic_year_id      uuid REFERENCES academic_years(id),
    is_open               boolean NOT NULL DEFAULT false,
    class_ids             uuid[] NOT NULL DEFAULT '{}', -- classes taking applications; empty = none
    intro                 text NOT NULL DEFAULT '' CHECK (length(intro) <= 4000),
    application_fee_minor bigint NOT NULL DEFAULT 0 CHECK (application_fee_minor >= 0),
    fields                jsonb NOT NULL DEFAULT '[]', -- extra questions [{key,label,type,required,options}]
    closes_on             date,
    updated_by            uuid REFERENCES users(id),
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_admission_form_configs__branch UNIQUE (tenant_id, branch_id)
);
SELECT setup_tenant_table('admission_form_configs');

CREATE TABLE admission_applications (
    id                    uuid PRIMARY KEY,
    tenant_id             uuid NOT NULL REFERENCES tenants(id),
    branch_id             uuid NOT NULL REFERENCES branches(id),
    academic_year_id      uuid NOT NULL REFERENCES academic_years(id),
    class_id              uuid NOT NULL REFERENCES classes(id),
    enquiry_id            uuid REFERENCES admission_enquiries(id),
    application_no        text NOT NULL,
    source                text NOT NULL DEFAULT 'office' CHECK (source IN ('office','online')),
    first_name            text NOT NULL CHECK (length(first_name) BETWEEN 1 AND 80),
    last_name             text NOT NULL DEFAULT '' CHECK (length(last_name) <= 80),
    dob                   date NOT NULL,
    gender                text NOT NULL CHECK (gender IN ('male','female','other')),
    previous_school       text,
    guardian_name         text NOT NULL CHECK (length(guardian_name) BETWEEN 2 AND 120),
    guardian_relationship text NOT NULL DEFAULT 'father'
                          CHECK (guardian_relationship IN ('father','mother','guardian','grandparent','sibling','uncle','aunt','other')),
    guardian_phone        text NOT NULL CHECK (length(guardian_phone) BETWEEN 5 AND 30),
    guardian_email        text,
    address               text,
    answers               jsonb NOT NULL DEFAULT '{}', -- extra questions of the form
    status                text NOT NULL DEFAULT 'submitted'
                          CHECK (status IN ('submitted','test_scheduled','accepted','waitlisted','rejected','enrolled','withdrawn')),
    test_at               timestamptz,
    test_venue            text,
    test_score            integer CHECK (test_score >= 0),  -- hundredths
    test_max              integer CHECK (test_max > 0),     -- hundredths
    test_remarks          text,
    fee_minor             bigint NOT NULL DEFAULT 0 CHECK (fee_minor >= 0),
    fee_paid_at           timestamptz,
    fee_reference         text,
    decision_note         text,
    decided_at            timestamptz,
    decided_by            uuid REFERENCES users(id),
    offer_expires_on      date,
    student_id            uuid REFERENCES students(id),
    enrolled_at           timestamptz,
    created_by            uuid REFERENCES users(id),
    updated_by            uuid REFERENCES users(id),
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_admission_applications__no UNIQUE (tenant_id, application_no),
    CONSTRAINT ck_admission_applications__test CHECK (test_score IS NULL OR test_max IS NOT NULL AND test_score <= test_max)
);
SELECT setup_tenant_table('admission_applications');
CREATE INDEX ix_admission_applications__list ON admission_applications (tenant_id, branch_id, academic_year_id, created_at DESC, id DESC);
CREATE INDEX ix_admission_applications__class ON admission_applications (tenant_id, academic_year_id, class_id, status);
-- One application per enquiry.
CREATE UNIQUE INDEX ux_admission_applications__enquiry ON admission_applications (enquiry_id) WHERE enquiry_id IS NOT NULL;

ALTER TABLE admission_enquiries
    ADD CONSTRAINT fk_admission_enquiries__application FOREIGN KEY (application_id) REFERENCES admission_applications(id);

INSERT INTO permissions (code, module, description) VALUES
    ('admissions.enquiry.manage', 'admissions', 'Log and follow up admission enquiries'),
    ('admissions.application.view', 'admissions', 'View admission applications and seat availability'),
    ('admissions.application.manage', 'admissions', 'Enter applications, schedule tests and record scores and fees'),
    ('admissions.application.decide', 'admissions', 'Accept, waitlist or reject applications and enrol accepted applicants'),
    ('admissions.setup.manage', 'admissions', 'Configure the online application form')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, g.code
FROM roles r
JOIN (VALUES
    ('owner', 'admissions.enquiry.manage'), ('owner', 'admissions.application.view'),
    ('owner', 'admissions.application.manage'), ('owner', 'admissions.application.decide'),
    ('owner', 'admissions.setup.manage'),
    ('principal', 'admissions.enquiry.manage'), ('principal', 'admissions.application.view'),
    ('principal', 'admissions.application.manage'), ('principal', 'admissions.application.decide'),
    ('principal', 'admissions.setup.manage'),
    ('branch_admin', 'admissions.enquiry.manage'), ('branch_admin', 'admissions.application.view'),
    ('branch_admin', 'admissions.application.manage'), ('branch_admin', 'admissions.application.decide'),
    ('receptionist', 'admissions.enquiry.manage'), ('receptionist', 'admissions.application.view'),
    ('receptionist', 'admissions.application.manage')
) AS g(role_code, code) ON g.role_code = r.code
WHERE r.is_system
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'admissions.%';
DELETE FROM permissions WHERE code LIKE 'admissions.%';
ALTER TABLE admission_enquiries DROP CONSTRAINT IF EXISTS fk_admission_enquiries__application;
DROP TABLE IF EXISTS admission_applications, admission_form_configs, enquiry_followups, admission_enquiries;
