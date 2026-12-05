-- M05 Admissions (2.6, D039). Reads of other modules' tables are single-row lookups (D022).

-- ── Lookups ──

-- name: AdmPublicTenant :one
-- Public form: the school by slug (tenants has no RLS).
SELECT id, name, currency, timezone, brand_hue, status FROM tenants WHERE slug = @slug AND deleted_at IS NULL;

-- name: AdmBranchByCode :one
SELECT id, name, code FROM branches WHERE tenant_id = @tenant_id AND upper(code) = upper(@code::text) AND deleted_at IS NULL;

-- name: AdmBranch :one
SELECT id, name, code FROM branches WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: AdmYear :one
SELECT id, branch_id, name, status, start_date, end_date FROM academic_years WHERE tenant_id = @tenant_id AND id = @id;

-- name: AdmActiveYear :one
SELECT id, branch_id, name, status, start_date, end_date FROM academic_years
WHERE tenant_id = @tenant_id AND branch_id = @branch_id AND status = 'active';

-- name: AdmClass :one
SELECT id, name, branch_id FROM classes WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: AdmClasses :many
SELECT id, name FROM classes WHERE tenant_id = @tenant_id AND branch_id = @branch_id AND deleted_at IS NULL ORDER BY sort, name;

-- name: AdmUserName :one
SELECT full_name FROM users WHERE id = @id;

-- name: AdmStaffUsers :many
-- People enquiries can be assigned to: active staff members (owner included).
SELECT u.id, u.full_name FROM tenant_memberships m JOIN users u ON u.id = m.user_id
WHERE m.tenant_id = @tenant_id AND m.status = 'active' AND m.user_type IN ('owner', 'staff') AND u.deleted_at IS NULL
ORDER BY u.full_name;

-- name: AdmGuardianByPhone :one
-- Enrolment reuses an existing guardian (siblings) instead of creating a duplicate.
SELECT id FROM guardians WHERE tenant_id = @tenant_id AND phone = @phone AND deleted_at IS NULL ORDER BY created_at LIMIT 1;

-- ── Enquiries ──

-- name: AdmInsertEnquiry :exec
INSERT INTO admission_enquiries (id, tenant_id, branch_id, academic_year_id, class_id, student_name, dob, gender,
    guardian_name, phone, email, source, status, assigned_to, next_follow_up, notes, created_by)
VALUES (@id, @tenant_id, @branch_id, sqlc.narg(academic_year_id), sqlc.narg(class_id), @student_name, sqlc.narg(dob),
    sqlc.narg(gender), @guardian_name, @phone, sqlc.narg(email), @source, 'new', sqlc.narg(assigned_to),
    sqlc.narg(next_follow_up), sqlc.narg(notes), sqlc.narg(created_by));

-- name: AdmUpdateEnquiry :exec
UPDATE admission_enquiries SET academic_year_id = sqlc.narg(academic_year_id), class_id = sqlc.narg(class_id),
    student_name = @student_name, dob = sqlc.narg(dob), gender = sqlc.narg(gender), guardian_name = @guardian_name,
    phone = @phone, email = sqlc.narg(email), source = @source, assigned_to = sqlc.narg(assigned_to),
    next_follow_up = sqlc.narg(next_follow_up), notes = sqlc.narg(notes)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AdmSetEnquiryStatus :exec
UPDATE admission_enquiries SET status = @status, lost_reason = sqlc.narg(lost_reason),
    next_follow_up = CASE WHEN @status IN ('applied', 'lost') THEN NULL ELSE next_follow_up END
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AdmLinkEnquiry :exec
UPDATE admission_enquiries SET status = 'applied', application_id = @application_id, next_follow_up = NULL, lost_reason = NULL
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AdmDeleteEnquiry :execrows
DELETE FROM admission_enquiries WHERE tenant_id = @tenant_id AND id = @id AND application_id IS NULL;

-- name: AdmGetEnquiry :one
SELECT e.*, COALESCE(c.name, '')::text AS class_name, COALESCE(u.full_name, '')::text AS assigned_name,
       b.name AS branch_name, COALESCE(a.application_no, '')::text AS application_no
FROM admission_enquiries e
JOIN branches b ON b.id = e.branch_id
LEFT JOIN classes c ON c.id = e.class_id
LEFT JOIN users u ON u.id = e.assigned_to
LEFT JOIN admission_applications a ON a.id = e.application_id
WHERE e.tenant_id = @tenant_id AND e.id = @id;

-- name: AdmListEnquiries :many
SELECT e.id, e.branch_id, e.class_id, COALESCE(c.name, '')::text AS class_name, e.student_name, e.guardian_name,
       e.phone, e.source, e.status, e.assigned_to, COALESCE(u.full_name, '')::text AS assigned_name,
       e.next_follow_up, e.application_id, e.created_at, e.last_contact_at
FROM admission_enquiries e
LEFT JOIN classes c ON c.id = e.class_id
LEFT JOIN users u ON u.id = e.assigned_to
WHERE e.tenant_id = @tenant_id
  AND (sqlc.narg(branch_id)::uuid IS NULL OR e.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(status)::text IS NULL OR e.status = sqlc.narg(status)::text)
  AND (sqlc.narg(source)::text IS NULL OR e.source = sqlc.narg(source)::text)
  AND (sqlc.narg(class_id)::uuid IS NULL OR e.class_id = sqlc.narg(class_id)::uuid)
  AND (sqlc.narg(assigned_to)::uuid IS NULL OR e.assigned_to = sqlc.narg(assigned_to)::uuid)
  AND (sqlc.narg(due_by)::date IS NULL OR (e.next_follow_up <= sqlc.narg(due_by)::date AND e.status IN ('new', 'contacted', 'visited')))
  AND (sqlc.narg(q)::text IS NULL OR e.student_name ILIKE '%' || sqlc.narg(q) || '%'
       OR e.guardian_name ILIKE '%' || sqlc.narg(q) || '%' OR e.phone LIKE '%' || sqlc.narg(q) || '%')
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL OR (e.created_at, e.id) < (sqlc.narg(cursor_ts)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY e.created_at DESC, e.id DESC
LIMIT @lim;

-- name: AdmEnquiryCounts :many
-- Pipeline counts and follow-ups due by @today.
SELECT e.status, count(*) AS n,
       count(*) FILTER (WHERE e.next_follow_up <= @today::date AND e.status IN ('new', 'contacted', 'visited')) AS due
FROM admission_enquiries e
WHERE e.tenant_id = @tenant_id
  AND (sqlc.narg(branch_id)::uuid IS NULL OR e.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
GROUP BY e.status;

-- name: AdmTouchEnquiry :exec
-- After a follow-up: remember the contact, move a new enquiry to contacted and set the next follow-up.
UPDATE admission_enquiries SET last_contact_at = GREATEST(COALESCE(last_contact_at, @at), @at),
    status = CASE WHEN status = 'new' THEN 'contacted' ELSE status END,
    next_follow_up = sqlc.narg(next_follow_up)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AdmInsertFollowup :exec
INSERT INTO enquiry_followups (id, tenant_id, enquiry_id, at, mode, note, by_user_id)
VALUES (@id, @tenant_id, @enquiry_id, @at, @mode, @note, sqlc.narg(by_user_id));

-- name: AdmFollowups :many
SELECT f.id, f.at, f.mode, f.note, COALESCE(u.full_name, '')::text AS by_name
FROM enquiry_followups f LEFT JOIN users u ON u.id = f.by_user_id
WHERE f.tenant_id = @tenant_id AND f.enquiry_id = @enquiry_id
ORDER BY f.at DESC, f.id DESC;

-- ── Form ──

-- name: AdmGetForm :one
SELECT * FROM admission_form_configs WHERE tenant_id = @tenant_id AND branch_id = @branch_id;

-- name: AdmUpsertForm :exec
INSERT INTO admission_form_configs (id, tenant_id, branch_id, academic_year_id, is_open, class_ids, intro,
    application_fee_minor, fields, closes_on, updated_by)
VALUES (@id, @tenant_id, @branch_id, sqlc.narg(academic_year_id), @is_open, @class_ids, @intro,
    @application_fee_minor, @fields, sqlc.narg(closes_on), sqlc.narg(updated_by))
ON CONFLICT (tenant_id, branch_id) DO UPDATE SET academic_year_id = EXCLUDED.academic_year_id,
    is_open = EXCLUDED.is_open, class_ids = EXCLUDED.class_ids, intro = EXCLUDED.intro,
    application_fee_minor = EXCLUDED.application_fee_minor, fields = EXCLUDED.fields,
    closes_on = EXCLUDED.closes_on, updated_by = EXCLUDED.updated_by;

-- ── Applications ──

-- name: AdmInsertApplication :exec
INSERT INTO admission_applications (id, tenant_id, branch_id, academic_year_id, class_id, enquiry_id, application_no,
    source, first_name, last_name, dob, gender, previous_school, guardian_name, guardian_relationship, guardian_phone,
    guardian_email, address, answers, fee_minor, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @class_id, sqlc.narg(enquiry_id), @application_no,
    @source, @first_name, @last_name, @dob, @gender, sqlc.narg(previous_school), @guardian_name,
    @guardian_relationship, @guardian_phone, sqlc.narg(guardian_email), sqlc.narg(address), @answers, @fee_minor,
    sqlc.narg(created_by));

-- name: AdmUpdateApplication :exec
UPDATE admission_applications SET class_id = @class_id, first_name = @first_name, last_name = @last_name, dob = @dob,
    gender = @gender, previous_school = sqlc.narg(previous_school), guardian_name = @guardian_name,
    guardian_relationship = @guardian_relationship, guardian_phone = @guardian_phone,
    guardian_email = sqlc.narg(guardian_email), address = sqlc.narg(address), answers = @answers,
    updated_by = sqlc.narg(updated_by)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AdmLockApplication :one
SELECT id, branch_id, academic_year_id, class_id, status, student_id FROM admission_applications
WHERE tenant_id = @tenant_id AND id = @id FOR UPDATE;

-- name: AdmScheduleTest :exec
UPDATE admission_applications SET status = CASE WHEN status = 'submitted' THEN 'test_scheduled' ELSE status END,
    test_at = @test_at, test_venue = sqlc.narg(test_venue), updated_by = sqlc.narg(updated_by)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AdmRecordScore :exec
UPDATE admission_applications SET test_score = sqlc.narg(test_score), test_max = sqlc.narg(test_max),
    test_remarks = sqlc.narg(test_remarks), updated_by = sqlc.narg(updated_by)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AdmRecordFee :exec
UPDATE admission_applications SET fee_paid_at = sqlc.narg(fee_paid_at), fee_reference = sqlc.narg(fee_reference),
    updated_by = sqlc.narg(updated_by)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AdmDecide :exec
UPDATE admission_applications SET status = @status, decision_note = sqlc.narg(decision_note), decided_at = @now,
    decided_by = sqlc.narg(decided_by), offer_expires_on = sqlc.narg(offer_expires_on), updated_by = sqlc.narg(decided_by)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AdmEnrolled :exec
UPDATE admission_applications SET status = 'enrolled', student_id = @student_id, enrolled_at = @now,
    updated_by = sqlc.narg(updated_by)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AdmGetApplication :one
SELECT a.*, c.name AS class_name, b.name AS branch_name, y.name AS year_name,
       COALESCE(du.full_name, '')::text AS decided_by_name, COALESCE(s.admission_no, '')::text AS admission_no
FROM admission_applications a
JOIN classes c ON c.id = a.class_id
JOIN branches b ON b.id = a.branch_id
JOIN academic_years y ON y.id = a.academic_year_id
LEFT JOIN users du ON du.id = a.decided_by
LEFT JOIN students s ON s.id = a.student_id
WHERE a.tenant_id = @tenant_id AND a.id = @id;

-- name: AdmListApplications :many
SELECT a.id, a.branch_id, a.academic_year_id, a.class_id, c.name AS class_name, a.application_no, a.source,
       a.first_name, a.last_name, a.dob, a.gender, a.guardian_name, a.guardian_phone, a.status, a.test_at,
       a.test_score, a.test_max, a.fee_minor, a.fee_paid_at, a.student_id, a.created_at
FROM admission_applications a
JOIN classes c ON c.id = a.class_id
WHERE a.tenant_id = @tenant_id
  AND (sqlc.narg(branch_id)::uuid IS NULL OR a.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR a.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR a.academic_year_id = sqlc.narg(academic_year_id)::uuid)
  AND (sqlc.narg(class_id)::uuid IS NULL OR a.class_id = sqlc.narg(class_id)::uuid)
  AND (sqlc.narg(status)::text IS NULL OR a.status = sqlc.narg(status)::text)
  AND (sqlc.narg(source)::text IS NULL OR a.source = sqlc.narg(source)::text)
  AND (sqlc.narg(q)::text IS NULL OR (a.first_name || ' ' || a.last_name) ILIKE '%' || sqlc.narg(q) || '%'
       OR a.application_no ILIKE '%' || sqlc.narg(q) || '%' OR a.guardian_phone LIKE '%' || sqlc.narg(q) || '%'
       OR a.guardian_name ILIKE '%' || sqlc.narg(q) || '%')
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL OR (a.created_at, a.id) < (sqlc.narg(cursor_ts)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY a.created_at DESC, a.id DESC
LIMIT @lim;

-- name: AdmApplicationCounts :many
SELECT a.status, count(*) AS n FROM admission_applications a
WHERE a.tenant_id = @tenant_id AND a.academic_year_id = @academic_year_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR a.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
GROUP BY a.status;

-- name: AdmDuplicate :one
-- Another open application for the same child (name + date of birth) in the same year.
SELECT id, application_no FROM admission_applications
WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id AND id <> @id
  AND lower(first_name) = lower(@first_name::text) AND lower(last_name) = lower(@last_name::text) AND dob = @dob
  AND status NOT IN ('rejected', 'withdrawn')
LIMIT 1;

-- ── Seats ──

-- name: AdmSeats :many
-- Per class of a branch's year: capacity (unlimited when it has no sections or one has no capacity), enrolled
-- students, accepted applicants not yet enrolled and applications still being decided.
SELECT c.id AS class_id, c.name AS class_name,
       (count(s.id) = 0 OR bool_or(s.capacity IS NULL))::bool AS unlimited,
       COALESCE(sum(s.capacity), 0)::int AS capacity,
       (SELECT count(*) FROM enrollments e WHERE e.tenant_id = c.tenant_id AND e.class_id = c.id
            AND e.academic_year_id = @academic_year_id AND e.status = 'active')::int AS enrolled,
       (SELECT count(*) FROM admission_applications a WHERE a.tenant_id = c.tenant_id AND a.class_id = c.id
            AND a.academic_year_id = @academic_year_id AND a.status = 'accepted')::int AS accepted,
       (SELECT count(*) FROM admission_applications a WHERE a.tenant_id = c.tenant_id AND a.class_id = c.id
            AND a.academic_year_id = @academic_year_id AND a.status IN ('submitted', 'test_scheduled', 'waitlisted'))::int AS pending
FROM classes c
LEFT JOIN sections s ON s.class_id = c.id AND s.academic_year_id = @academic_year_id
WHERE c.tenant_id = @tenant_id AND c.branch_id = @branch_id AND c.deleted_at IS NULL
GROUP BY c.id, c.name, c.sort
ORDER BY c.sort, c.name;

-- name: AdmSectionsOf :many
SELECT s.id, s.name, s.capacity,
       (SELECT count(*) FROM enrollments e WHERE e.section_id = s.id AND e.status = 'active')::int AS enrolled
FROM sections s
WHERE s.tenant_id = @tenant_id AND s.class_id = @class_id AND s.academic_year_id = @academic_year_id
ORDER BY s.name;

-- name: AdmTenantZone :one
SELECT timezone FROM tenants WHERE id = @id;

-- ── Documents (D045) ──

-- name: AdmListDocuments :many
SELECT d.id, d.type, d.file_id, f.file_name, f.mime, f.size_bytes, d.created_at
FROM application_documents d
JOIN files f ON f.tenant_id = d.tenant_id AND f.id = d.file_id
WHERE d.tenant_id = @tenant_id AND d.application_id = @application_id
ORDER BY d.created_at, d.id;

-- name: AdmDocumentFileOK :one
-- A ready applicant-document file that no application uses yet.
SELECT (EXISTS (SELECT 1 FROM files f WHERE f.tenant_id = @tenant_id::uuid AND f.id = @file_id::uuid
                 AND f.owner_type = 'application_document' AND f.status = 'ready' AND f.deleted_at IS NULL)
    AND NOT EXISTS (SELECT 1 FROM application_documents d WHERE d.tenant_id = @tenant_id::uuid AND d.file_id = @file_id::uuid))::boolean AS ok;

-- name: AdmInsertDocument :exec
INSERT INTO application_documents (id, tenant_id, application_id, type, file_id, created_by)
VALUES (@id, @tenant_id, @application_id, @type, @file_id, sqlc.narg(created_by));

-- name: AdmDeleteDocument :execrows
DELETE FROM application_documents WHERE tenant_id = @tenant_id AND application_id = @application_id AND id = @id;

-- name: AdmCountDocuments :one
SELECT count(*) FROM application_documents WHERE tenant_id = @tenant_id AND application_id = @application_id;
