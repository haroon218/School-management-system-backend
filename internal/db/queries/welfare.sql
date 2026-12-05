-- Student welfare (M21): health (4.7, D065).

-- name: WfTenantZone :one
SELECT timezone FROM tenants WHERE id = @id;

-- name: WfStudent :one
SELECT s.id, s.branch_id, s.full_name, s.admission_no, s.status, COALESCE(s.blood_group, '')::text AS blood_group,
       COALESCE(s.medical_notes, '')::text AS medical_notes,
       COALESCE((SELECT c.name || COALESCE(' ' || sec.name, '') FROM enrollments en
                 JOIN classes c ON c.id = en.class_id
                 LEFT JOIN sections sec ON sec.id = en.section_id
                 WHERE en.tenant_id = s.tenant_id AND en.student_id = s.id AND en.status = 'active'
                 ORDER BY en.enrolled_on DESC LIMIT 1), '')::text AS class_name
FROM students s
WHERE s.tenant_id = @tenant_id AND s.id = @id AND s.deleted_at IS NULL;

-- name: WfGuardianOf :one
SELECT EXISTS (SELECT 1 FROM student_guardians sg JOIN guardians g ON g.id = sg.guardian_id
               JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id AND m.status = 'active'
               WHERE sg.tenant_id = @tenant_id AND sg.student_id = @student_id AND g.user_id = @user_id)::bool;

-- ── Medical profile ──

-- name: WfProfile :one
SELECT allergies, conditions, COALESCE(medications, '')::text AS medications,
       COALESCE(dietary_notes, '')::text AS dietary_notes, COALESCE(doctor_name, '')::text AS doctor_name,
       COALESCE(doctor_phone, '')::text AS doctor_phone, COALESCE(emergency_notes, '')::text AS emergency_notes,
       updated_at
FROM medical_profiles WHERE tenant_id = @tenant_id AND student_id = @student_id;

-- name: WfUpsertProfile :exec
INSERT INTO medical_profiles (id, tenant_id, student_id, allergies, conditions, medications, dietary_notes, doctor_name,
                              doctor_phone, emergency_notes, updated_by)
VALUES (@id, @tenant_id, @student_id, @allergies, @conditions, sqlc.narg(medications), sqlc.narg(dietary_notes),
        sqlc.narg(doctor_name), sqlc.narg(doctor_phone), sqlc.narg(emergency_notes), sqlc.narg(updated_by))
ON CONFLICT (tenant_id, student_id) DO UPDATE SET
    allergies = EXCLUDED.allergies, conditions = EXCLUDED.conditions, medications = EXCLUDED.medications,
    dietary_notes = EXCLUDED.dietary_notes, doctor_name = EXCLUDED.doctor_name, doctor_phone = EXCLUDED.doctor_phone,
    emergency_notes = EXCLUDED.emergency_notes, updated_by = EXCLUDED.updated_by;

-- name: WfAlerts :many
-- Students of the caller's branches with allergies or conditions on file (current enrolment), optionally one class/section.
SELECT s.id, s.full_name, s.admission_no, c.name AS class_name, COALESCE(sec.name, '')::text AS section_name,
       mp.allergies, mp.conditions, COALESCE(mp.medications, '')::text AS medications
FROM medical_profiles mp
JOIN students s ON s.id = mp.student_id AND s.deleted_at IS NULL AND s.status = 'active'
JOIN enrollments en ON en.tenant_id = s.tenant_id AND en.student_id = s.id AND en.status = 'active'
JOIN classes c ON c.id = en.class_id
LEFT JOIN sections sec ON sec.id = en.section_id
WHERE mp.tenant_id = @tenant_id
  AND (cardinality(mp.allergies) > 0 OR cardinality(mp.conditions) > 0)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR s.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(class_id)::uuid IS NULL OR en.class_id = sqlc.narg(class_id)::uuid)
  AND (sqlc.narg(section_id)::uuid IS NULL OR en.section_id = sqlc.narg(section_id)::uuid)
  AND (@q::text = '' OR s.full_name ILIKE '%' || @q::text || '%' OR s.admission_no ILIKE '%' || @q::text || '%'
       OR array_to_string(mp.allergies, ' ') ILIKE '%' || @q::text || '%'
       OR array_to_string(mp.conditions, ' ') ILIKE '%' || @q::text || '%')
ORDER BY c.name, sec.name NULLS FIRST, s.full_name
LIMIT 1000;

-- ── Vaccinations ──

-- name: WfVaccinations :many
SELECT id, vaccine, dose, given_on, COALESCE(notes, '')::text AS notes
FROM vaccinations WHERE tenant_id = @tenant_id AND student_id = @student_id
ORDER BY given_on DESC, vaccine;

-- name: WfInsertVaccination :exec
INSERT INTO vaccinations (id, tenant_id, student_id, vaccine, dose, given_on, notes, recorded_by)
VALUES (@id, @tenant_id, @student_id, @vaccine, @dose, @given_on, sqlc.narg(notes), sqlc.narg(recorded_by));

-- name: WfVaccination :one
SELECT id, student_id FROM vaccinations WHERE tenant_id = @tenant_id AND id = @id;

-- name: WfDeleteVaccination :exec
DELETE FROM vaccinations WHERE tenant_id = @tenant_id AND id = @id;

-- ── Infirmary ──

-- name: WfInsertVisit :exec
INSERT INTO infirmary_visits (id, tenant_id, branch_id, student_id, visited_at, complaint, temperature_dc, treatment,
                              medication_given, outcome, guardian_informed, notes, attended_by)
VALUES (@id, @tenant_id, @branch_id, @student_id, @visited_at, @complaint, sqlc.narg(temperature_dc), sqlc.narg(treatment),
        sqlc.narg(medication_given), @outcome, @guardian_informed, sqlc.narg(notes), sqlc.narg(attended_by));

-- name: WfUpdateVisit :exec
UPDATE infirmary_visits SET visited_at = @visited_at, complaint = @complaint, temperature_dc = sqlc.narg(temperature_dc),
    treatment = sqlc.narg(treatment), medication_given = sqlc.narg(medication_given), outcome = @outcome,
    guardian_informed = @guardian_informed, notes = sqlc.narg(notes)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: WfDeleteVisit :exec
DELETE FROM infirmary_visits WHERE tenant_id = @tenant_id AND id = @id;

-- name: WfVisits :many
SELECT v.id, v.branch_id, v.student_id, s.full_name AS student_name, s.admission_no, v.visited_at, v.complaint,
       v.temperature_dc, COALESCE(v.treatment, '')::text AS treatment,
       COALESCE(v.medication_given, '')::text AS medication_given, v.outcome, v.guardian_informed,
       COALESCE(v.notes, '')::text AS notes, COALESCE(u.full_name, '')::text AS attended_by_name,
       (cardinality(COALESCE(mp.allergies, '{}')) > 0 OR cardinality(COALESCE(mp.conditions, '{}')) > 0)::bool AS has_alert
FROM infirmary_visits v
JOIN students s ON s.id = v.student_id
LEFT JOIN users u ON u.id = v.attended_by
LEFT JOIN medical_profiles mp ON mp.tenant_id = v.tenant_id AND mp.student_id = v.student_id
WHERE v.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR v.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(id)::uuid IS NULL OR v.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(student_id)::uuid IS NULL OR v.student_id = sqlc.narg(student_id)::uuid)
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR v.visited_at >= sqlc.narg(from_at)::timestamptz)
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR v.visited_at < sqlc.narg(to_at)::timestamptz)
  AND (@outcome::text = '' OR v.outcome = @outcome::text)
  AND (@q::text = '' OR s.full_name ILIKE '%' || @q::text || '%' OR s.admission_no ILIKE '%' || @q::text || '%'
       OR v.complaint ILIKE '%' || @q::text || '%')
ORDER BY v.visited_at DESC, v.id DESC
LIMIT 500;
