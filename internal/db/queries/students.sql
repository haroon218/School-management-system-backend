-- M04 Students & guardians.

-- ── Students ────────────────────────────────────────────────────────────
-- The listing joins each student's enrollment in the given year, or their latest one when no year is given.
-- name: ListStudents :many
SELECT s.id, s.branch_id, s.admission_no, s.full_name, s.first_name, s.last_name, s.gender, s.dob, s.status,
       s.photo_file_id, s.created_at, s.custom_fields,
       en.id AS enrollment_id, en.academic_year_id, en.class_id, COALESCE(c.name, '')::text AS class_name,
       en.section_id, COALESCE(sc.name, '')::text AS section_name, en.roll_no, en.status AS enrollment_status
FROM students s
LEFT JOIN enrollments en ON en.id = (
    SELECT e.id FROM enrollments e
    WHERE e.student_id = s.id AND e.status <> 'transferred'
      AND (sqlc.narg(academic_year_id)::uuid IS NULL OR e.academic_year_id = sqlc.narg(academic_year_id)::uuid)
    ORDER BY e.enrolled_on DESC, e.created_at DESC
    LIMIT 1
)
LEFT JOIN classes c ON c.id = en.class_id
LEFT JOIN sections sc ON sc.id = en.section_id
WHERE s.tenant_id = @tenant_id AND s.deleted_at IS NULL
  AND (sqlc.narg(branch_id)::uuid IS NULL OR s.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR s.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(status)::text IS NULL OR s.status = sqlc.narg(status)::text)
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR en.id IS NOT NULL)
  AND (sqlc.narg(class_id)::uuid IS NULL OR en.class_id = sqlc.narg(class_id)::uuid)
  AND (sqlc.narg(section_id)::uuid IS NULL OR en.section_id = sqlc.narg(section_id)::uuid)
  AND (sqlc.narg(custom)::jsonb IS NULL OR s.custom_fields @> sqlc.narg(custom)::jsonb)
  AND (sqlc.narg(q)::text IS NULL OR s.full_name ILIKE '%' || sqlc.narg(q) || '%'
       OR s.admission_no ILIKE '%' || sqlc.narg(q) || '%'
       OR EXISTS (SELECT 1 FROM student_guardians sg JOIN guardians g ON g.id = sg.guardian_id
                  WHERE sg.student_id = s.id AND g.deleted_at IS NULL AND g.phone LIKE '%' || sqlc.narg(q) || '%'))
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL
       OR (s.created_at, s.id) < (sqlc.narg(cursor_ts)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY s.created_at DESC, s.id DESC
LIMIT @lim;

-- name: GetStudent :one
SELECT s.id, s.branch_id, s.admission_no, s.first_name, s.last_name, s.full_name, s.dob, s.gender, s.blood_group,
       s.national_id, s.religion, s.nationality, s.photo_file_id, s.address, s.previous_school,
       s.medical_notes, s.admission_date, s.category, s.house_id, s.status, s.custom_fields, s.created_at, s.updated_at
FROM students s WHERE s.tenant_id = @tenant_id AND s.id = @id AND s.deleted_at IS NULL;

-- name: InsertStudent :exec
INSERT INTO students (id, tenant_id, branch_id, admission_no, first_name, last_name, dob, gender, blood_group, national_id,
                      religion, nationality, address, previous_school, medical_notes, admission_date, category, house_id,
                      custom_fields, created_by)
VALUES (@id, @tenant_id, @branch_id, @admission_no, @first_name, @last_name, @dob, @gender, @blood_group, @national_id,
        @religion, @nationality, @address, @previous_school, @medical_notes, @admission_date, @category, @house_id,
        @custom_fields, @created_by);

-- name: UpdateStudent :exec
UPDATE students SET first_name = @first_name, last_name = @last_name, dob = @dob, gender = @gender,
    blood_group = @blood_group, national_id = @national_id, religion = @religion, nationality = @nationality,
    address = @address, previous_school = @previous_school, medical_notes = @medical_notes,
    admission_date = @admission_date, category = @category, house_id = @house_id, custom_fields = @custom_fields,
    updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ArchiveStudent :exec
UPDATE students SET deleted_at = now(), updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- name: StudentsHouseBranch :one
SELECT branch_id FROM houses WHERE tenant_id = @tenant_id AND id = @id;

-- ── Guardians ───────────────────────────────────────────────────────────
-- name: SearchGuardians :many
SELECT g.id, g.full_name, g.phone, g.email, g.user_id,
       (SELECT count(*) FROM student_guardians sg JOIN students s ON s.id = sg.student_id AND s.deleted_at IS NULL
        WHERE sg.guardian_id = g.id)::int AS student_count
FROM guardians g
WHERE g.tenant_id = @tenant_id AND g.deleted_at IS NULL
  AND (sqlc.narg(q)::text IS NULL OR g.full_name ILIKE '%' || sqlc.narg(q) || '%' OR g.phone LIKE '%' || sqlc.narg(q) || '%'
       OR g.alt_phone LIKE '%' || sqlc.narg(q) || '%' OR g.email::text ILIKE '%' || sqlc.narg(q) || '%'
       OR g.national_id = sqlc.narg(q)::text)
ORDER BY g.full_name
LIMIT @lim;

-- name: GetGuardian :one
SELECT g.id, g.user_id, g.full_name, g.phone, g.alt_phone, g.email, g.national_id, g.occupation, g.employer,
       g.annual_income_minor, g.address, g.photo_file_id, g.custom_fields, g.created_at,
       COALESCE(m.status, '')::text AS portal_status
FROM guardians g
LEFT JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id
WHERE g.tenant_id = @tenant_id AND g.id = @id AND g.deleted_at IS NULL;

-- name: LinkGuardianUser :exec
UPDATE guardians SET user_id = @user_id WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: GuardianByUser :one
SELECT id FROM guardians WHERE tenant_id = @tenant_id AND user_id = @user_id AND deleted_at IS NULL;

-- name: InsertGuardian :exec
INSERT INTO guardians (id, tenant_id, full_name, phone, alt_phone, email, national_id, occupation, employer,
                       annual_income_minor, address, custom_fields, created_by)
VALUES (@id, @tenant_id, @full_name, @phone, @alt_phone, @email, @national_id, @occupation, @employer,
        @annual_income_minor, @address, @custom_fields, @created_by);

-- name: UpdateGuardian :exec
UPDATE guardians SET full_name = @full_name, phone = @phone, alt_phone = @alt_phone, email = @email,
    national_id = @national_id, occupation = @occupation, employer = @employer,
    annual_income_minor = @annual_income_minor, address = @address, custom_fields = @custom_fields, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- ── Student ↔ guardian links ────────────────────────────────────────────
-- name: ListStudentGuardians :many
SELECT sg.guardian_id, g.full_name, g.phone, g.email, g.user_id, sg.relationship, sg.is_primary_contact,
       sg.is_fee_payer, sg.can_pickup, sg.lives_with, COALESCE(m.status, '')::text AS portal_status
FROM student_guardians sg JOIN guardians g ON g.id = sg.guardian_id
LEFT JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id
WHERE sg.tenant_id = @tenant_id AND sg.student_id = @student_id
ORDER BY sg.is_primary_contact DESC, g.full_name;

-- name: ListGuardianStudents :many
SELECT s.id, s.admission_no, s.full_name, s.branch_id, s.status, sg.relationship, sg.is_fee_payer
FROM student_guardians sg JOIN students s ON s.id = sg.student_id AND s.deleted_at IS NULL
WHERE sg.tenant_id = @tenant_id AND sg.guardian_id = @guardian_id
ORDER BY s.full_name;

-- name: UpsertStudentGuardian :exec
INSERT INTO student_guardians (id, tenant_id, student_id, guardian_id, relationship, is_primary_contact, is_fee_payer,
                               can_pickup, lives_with)
VALUES (@id, @tenant_id, @student_id, @guardian_id, @relationship, @is_primary_contact, @is_fee_payer, @can_pickup, @lives_with)
ON CONFLICT (student_id, guardian_id) DO UPDATE SET relationship = EXCLUDED.relationship,
    is_primary_contact = EXCLUDED.is_primary_contact, is_fee_payer = EXCLUDED.is_fee_payer,
    can_pickup = EXCLUDED.can_pickup, lives_with = EXCLUDED.lives_with;

-- name: ClearPrimaryContact :exec
UPDATE student_guardians SET is_primary_contact = false
WHERE tenant_id = @tenant_id AND student_id = @student_id AND guardian_id <> @keep_guardian_id AND is_primary_contact;

-- name: DeleteStudentGuardian :execrows
DELETE FROM student_guardians WHERE tenant_id = @tenant_id AND student_id = @student_id AND guardian_id = @guardian_id;

-- Siblings: other students sharing any guardian.
-- name: ListSiblings :many
SELECT DISTINCT s.id, s.admission_no, s.full_name, s.branch_id, s.status
FROM student_guardians mine
JOIN student_guardians other ON other.guardian_id = mine.guardian_id AND other.student_id <> mine.student_id
JOIN students s ON s.id = other.student_id AND s.deleted_at IS NULL
WHERE mine.tenant_id = @tenant_id AND mine.student_id = @student_id
ORDER BY s.full_name;

-- ── Enrollments ─────────────────────────────────────────────────────────
-- name: ListStudentEnrollments :many
SELECT e.id, e.academic_year_id, y.name AS academic_year_name, e.class_id, c.name AS class_name, e.section_id,
       COALESCE(sc.name, '')::text AS section_name, e.roll_no, e.status, e.enrolled_on, e.left_on, e.leave_reason
FROM enrollments e
JOIN academic_years y ON y.id = e.academic_year_id
JOIN classes c ON c.id = e.class_id
LEFT JOIN sections sc ON sc.id = e.section_id
WHERE e.tenant_id = @tenant_id AND e.student_id = @student_id
ORDER BY e.enrolled_on DESC, e.created_at DESC;

-- name: GetEnrollment :one
SELECT e.id, e.student_id, s.branch_id, e.academic_year_id, e.class_id, e.section_id, e.roll_no, e.status
FROM enrollments e JOIN students s ON s.id = e.student_id
WHERE e.tenant_id = @tenant_id AND e.id = @id;

-- name: InsertEnrollment :exec
INSERT INTO enrollments (id, tenant_id, student_id, academic_year_id, class_id, section_id, roll_no, enrolled_on, created_by)
VALUES (@id, @tenant_id, @student_id, @academic_year_id, @class_id, @section_id, @roll_no, @enrolled_on, @created_by);

-- name: UpdateEnrollmentPlacement :exec
UPDATE enrollments SET section_id = @section_id, roll_no = @roll_no, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- Lookups into M02/M03 for placement checks.
-- name: StudentsYear :one
SELECT branch_id, status FROM academic_years WHERE tenant_id = @tenant_id AND id = @id;

-- name: StudentsClassBranch :one
SELECT branch_id FROM classes WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: StudentsSection :one
SELECT sc.class_id, sc.academic_year_id, sc.capacity,
       (SELECT count(*) FROM enrollments e WHERE e.section_id = sc.id AND e.status = 'active')::int AS active_count
FROM sections sc WHERE sc.tenant_id = @tenant_id AND sc.id = @id;

-- name: StudentsBranchExists :one
SELECT EXISTS (SELECT 1 FROM branches WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL);

-- name: StuTenantTimezone :one
SELECT timezone FROM tenants WHERE id = @tenant_id;

-- ── Year-end promotion (M04, D041) ──

-- name: PromoYear :one
SELECT id, branch_id, name, status, start_date, end_date FROM academic_years WHERE tenant_id = @tenant_id AND id = @id;

-- name: PromoClasses :many
-- Classes of a branch in promotion order, with how many students are still active in the from-year and how
-- many of those already have a place in the to-year.
SELECT c.id, c.name, c.sort,
       count(e.id) FILTER (WHERE e.status = 'active')::int AS active,
       count(e.id) FILTER (WHERE e.status = 'active' AND EXISTS (
           SELECT 1 FROM enrollments n WHERE n.student_id = e.student_id AND n.academic_year_id = @to_year_id AND n.status <> 'transferred'))::int AS placed,
       count(e.id) FILTER (WHERE e.status IN ('promoted','detained','graduated','left'))::int AS done
FROM classes c
LEFT JOIN enrollments e ON e.class_id = c.id AND e.academic_year_id = @from_year_id
WHERE c.tenant_id = @tenant_id AND c.branch_id = @branch_id AND c.deleted_at IS NULL
GROUP BY c.id
ORDER BY c.sort, c.name;

-- name: PromoSections :many
-- Sections of a year with their active enrolment.
SELECT sc.id, sc.class_id, sc.name, sc.capacity,
       (SELECT count(*) FROM enrollments e WHERE e.section_id = sc.id AND e.status = 'active')::int AS enrolled
FROM sections sc JOIN classes c ON c.id = sc.class_id
WHERE sc.tenant_id = @tenant_id AND sc.academic_year_id = @academic_year_id
ORDER BY c.sort, sc.name;

-- name: PromoRoster :many
-- Active students of a class in the from-year and any place they already have in the to-year.
SELECT e.id AS enrollment_id, s.id AS student_id, s.full_name, s.admission_no, e.section_id,
       COALESCE(sc.name, '')::text AS section_name, COALESCE(e.roll_no, '')::text AS roll_no,
       n.id AS next_enrollment_id, COALESCE(nc.name, '')::text AS next_class_name
FROM enrollments e
JOIN students s ON s.id = e.student_id AND s.deleted_at IS NULL
LEFT JOIN sections sc ON sc.id = e.section_id
LEFT JOIN enrollments n ON n.student_id = e.student_id AND n.academic_year_id = @to_year_id AND n.status <> 'transferred'
LEFT JOIN classes nc ON nc.id = n.class_id
WHERE e.tenant_id = @tenant_id AND e.academic_year_id = @from_year_id AND e.class_id = @class_id AND e.status = 'active'
ORDER BY sc.name NULLS LAST, NULLIF(regexp_replace(COALESCE(e.roll_no, ''), '\D', '', 'g'), '')::int NULLS LAST, s.full_name;

-- name: PromoEnrollments :many
SELECT e.id, e.student_id, e.academic_year_id, e.class_id, e.status, s.branch_id, s.full_name, s.status AS student_status
FROM enrollments e JOIN students s ON s.id = e.student_id
WHERE e.tenant_id = @tenant_id AND e.id = ANY(@ids::uuid[])
FOR UPDATE OF e;

-- name: PromoCloseEnrollment :exec
UPDATE enrollments SET status = @status, left_on = @left_on, leave_reason = sqlc.narg(leave_reason), updated_by = sqlc.narg(updated_by)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: PromoSetStudentStatus :exec
UPDATE students SET status = @status, updated_by = sqlc.narg(updated_by) WHERE tenant_id = @tenant_id AND id = @id;

-- ── Documents (D045) ──

-- name: ListStudentDocuments :many
SELECT d.id, d.type, d.file_id, f.file_name, f.mime, f.size_bytes, d.verified_by, d.verified_at,
       COALESCE(vu.full_name, '')::text AS verified_by_name, d.created_at
FROM student_documents d
JOIN files f ON f.tenant_id = d.tenant_id AND f.id = d.file_id
LEFT JOIN users vu ON vu.id = d.verified_by
WHERE d.tenant_id = @tenant_id AND d.student_id = @student_id
ORDER BY d.created_at, d.id;

-- name: StudentDocumentFile :one
-- A ready student-document file that no student document uses yet.
SELECT (EXISTS (SELECT 1 FROM files f WHERE f.tenant_id = @tenant_id::uuid AND f.id = @file_id::uuid
                 AND f.owner_type = 'student_document' AND f.status = 'ready' AND f.deleted_at IS NULL)
    AND NOT EXISTS (SELECT 1 FROM student_documents d WHERE d.tenant_id = @tenant_id::uuid AND d.file_id = @file_id::uuid))::boolean AS ok;

-- name: InsertStudentDocument :exec
INSERT INTO student_documents (id, tenant_id, student_id, type, file_id, created_by)
VALUES (@id, @tenant_id, @student_id, @type, @file_id, @created_by);

-- name: GetStudentDocument :one
SELECT * FROM student_documents WHERE tenant_id = @tenant_id AND student_id = @student_id AND id = @id;

-- name: VerifyStudentDocument :exec
UPDATE student_documents SET verified_by = @verified_by, verified_at = @verified_at
WHERE tenant_id = @tenant_id AND id = @id;

-- name: DeleteStudentDocument :exec
DELETE FROM student_documents WHERE tenant_id = @tenant_id AND id = @id;

-- Plan capacity for new students (M00 rule: 402 plan_limit_reached). max_students -1 = unlimited.
-- name: StudentsCapacity :one
SELECT COALESCE((p.limits->>'students')::int, -1)::int AS max_students,
       (SELECT count(*) FROM students s WHERE s.tenant_id = t.id AND s.status = 'active' AND s.deleted_at IS NULL)::int AS active
FROM tenants t JOIN plans p ON p.id = t.plan_id
WHERE t.id = @tenant_id;
