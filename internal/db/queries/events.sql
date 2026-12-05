-- School events (M15, 4.10a, D068). Prefix Ev.

-- name: EvInsert :exec
INSERT INTO events (id, tenant_id, branch_id, academic_year_id, title, type, description, venue, starts_at, ends_at,
                    organiser_employee_id, budget_minor, requires_consent, consent_note, consent_due, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @title, @type, sqlc.narg(description), sqlc.narg(venue),
        @starts_at, @ends_at, sqlc.narg(organiser_employee_id), sqlc.narg(budget_minor), @requires_consent,
        sqlc.narg(consent_note), sqlc.narg(consent_due), sqlc.narg(created_by));

-- name: EvUpdate :exec
UPDATE events SET title = @title, type = @type, description = sqlc.narg(description), venue = sqlc.narg(venue),
    starts_at = @starts_at, ends_at = @ends_at, organiser_employee_id = sqlc.narg(organiser_employee_id),
    budget_minor = sqlc.narg(budget_minor), requires_consent = @requires_consent, consent_note = sqlc.narg(consent_note),
    consent_due = sqlc.narg(consent_due)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: EvSetStatus :exec
UPDATE events SET status = @status WHERE tenant_id = @tenant_id AND id = @id;

-- name: EvDelete :exec
DELETE FROM events WHERE tenant_id = @tenant_id AND id = @id;

-- name: EvHasRecords :one
-- Participants, spending or photos: the event can then only be cancelled, not deleted.
SELECT (EXISTS (SELECT 1 FROM event_participants a WHERE a.tenant_id = @tenant_id::uuid AND a.event_id = @event_id::uuid)
     OR EXISTS (SELECT 1 FROM event_expenses b WHERE b.tenant_id = @tenant_id::uuid AND b.event_id = @event_id::uuid)
     OR EXISTS (SELECT 1 FROM event_photos c WHERE c.tenant_id = @tenant_id::uuid AND c.event_id = @event_id::uuid))::bool;

-- name: EvList :many
SELECT ev.id, ev.branch_id, ev.academic_year_id, y.name AS year_name, ev.title, ev.type,
       COALESCE(ev.description, '')::text AS description, COALESCE(ev.venue, '')::text AS venue, ev.starts_at, ev.ends_at,
       ev.organiser_employee_id, COALESCE(e.full_name, '')::text AS organiser_name, e.user_id AS organiser_user_id,
       ev.budget_minor, ev.requires_consent, COALESCE(ev.consent_note, '')::text AS consent_note, ev.consent_due,
       ev.consent_requested_at, ev.status,
       (SELECT COALESCE(sum(x.amount_minor), 0) FROM event_expenses x WHERE x.tenant_id = ev.tenant_id AND x.event_id = ev.id)::bigint AS spent_minor,
       (SELECT count(*) FROM event_participants p WHERE p.tenant_id = ev.tenant_id AND p.event_id = ev.id AND p.student_id IS NOT NULL)::int AS student_count,
       (SELECT count(*) FROM event_participants p WHERE p.tenant_id = ev.tenant_id AND p.event_id = ev.id AND p.employee_id IS NOT NULL)::int AS staff_count,
       (SELECT count(*) FROM event_participants p WHERE p.tenant_id = ev.tenant_id AND p.event_id = ev.id AND p.consent_status = 'given')::int AS consent_given,
       (SELECT count(*) FROM event_participants p WHERE p.tenant_id = ev.tenant_id AND p.event_id = ev.id AND p.consent_status = 'declined')::int AS consent_declined,
       (SELECT count(*) FROM event_participants p WHERE p.tenant_id = ev.tenant_id AND p.event_id = ev.id AND p.consent_status = 'pending')::int AS consent_pending,
       (SELECT count(*) FROM event_photos ph WHERE ph.tenant_id = ev.tenant_id AND ph.event_id = ev.id)::int AS photo_count,
       ev.created_at
FROM events ev
JOIN academic_years y ON y.id = ev.academic_year_id
LEFT JOIN employees e ON e.id = ev.organiser_employee_id
WHERE ev.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR ev.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(id)::uuid IS NULL OR ev.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR ev.academic_year_id = sqlc.narg(academic_year_id)::uuid)
  AND (@type::text = '' OR ev.type = @type::text)
  AND (@status::text = '' OR ev.status = @status::text)
  AND (sqlc.narg(from_at)::timestamptz IS NULL OR ev.ends_at >= sqlc.narg(from_at)::timestamptz)
  AND (sqlc.narg(to_at)::timestamptz IS NULL OR ev.starts_at < sqlc.narg(to_at)::timestamptz)
  AND (sqlc.narg(organiser_user_id)::uuid IS NULL OR e.user_id = sqlc.narg(organiser_user_id)::uuid)
  AND (@q::text = '' OR ev.title ILIKE '%' || @q::text || '%' OR COALESCE(ev.venue, '') ILIKE '%' || @q::text || '%')
ORDER BY ev.starts_at DESC
LIMIT 500;

-- ── Participants ──

-- name: EvSectionStudents :many
-- Students actively enrolled in the sections (in the year, at the branch).
SELECT en.student_id FROM enrollments en
JOIN students s ON s.id = en.student_id AND s.deleted_at IS NULL AND s.status = 'active'
JOIN classes c ON c.id = en.class_id
WHERE en.tenant_id = @tenant_id AND en.academic_year_id = @academic_year_id AND en.status = 'active'
  AND c.branch_id = @branch_id AND en.section_id = ANY(@section_ids::uuid[]);

-- name: EvStudentInEvent :one
SELECT EXISTS (SELECT 1 FROM event_participants WHERE tenant_id = @tenant_id AND event_id = @event_id AND student_id = @student_id)::bool;

-- name: EvEmployeeInEvent :one
SELECT EXISTS (SELECT 1 FROM event_participants WHERE tenant_id = @tenant_id AND event_id = @event_id AND employee_id = @employee_id)::bool;

-- name: EvInsertParticipant :exec
INSERT INTO event_participants (id, tenant_id, event_id, student_id, employee_id, role, consent_status, added_by)
VALUES (@id, @tenant_id, @event_id, sqlc.narg(student_id), sqlc.narg(employee_id), sqlc.narg(role),
        sqlc.narg(consent_status), sqlc.narg(added_by));

-- name: EvParticipant :one
SELECT id, event_id, student_id, employee_id, consent_status FROM event_participants WHERE tenant_id = @tenant_id AND id = @id;

-- name: EvSetParticipantRole :exec
UPDATE event_participants SET role = sqlc.narg(role) WHERE tenant_id = @tenant_id AND id = @id;

-- name: EvDeleteParticipant :exec
DELETE FROM event_participants WHERE tenant_id = @tenant_id AND id = @id;

-- name: EvSetConsent :exec
UPDATE event_participants SET consent_status = @consent_status, consent_by = sqlc.narg(consent_by),
    consent_at = sqlc.narg(consent_at), consent_note = sqlc.narg(consent_note)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: EvStartConsent :exec
-- Students without a consent answer are now waiting for one.
UPDATE event_participants SET consent_status = 'pending'
WHERE tenant_id = @tenant_id AND event_id = @event_id AND student_id IS NOT NULL AND consent_status IS NULL;

-- name: EvClearConsent :exec
-- The event no longer needs consent.
UPDATE event_participants SET consent_status = NULL, consent_by = NULL, consent_at = NULL, consent_note = NULL
WHERE tenant_id = @tenant_id AND event_id = @event_id;

-- name: EvPendingStudents :many
SELECT student_id::uuid FROM event_participants
WHERE tenant_id = @tenant_id AND event_id = @event_id AND consent_status = 'pending';

-- name: EvMarkConsentRequested :exec
UPDATE events SET consent_requested_at = @at WHERE tenant_id = @tenant_id AND id = @id;

-- name: EvParticipants :many
SELECT p.id, p.student_id, p.employee_id, COALESCE(s.full_name, e.full_name, '')::text AS name,
       COALESCE(s.admission_no, e.employee_code, '')::text AS code,
       (CASE WHEN p.student_id IS NOT NULL THEN COALESCE((SELECT c.name || COALESCE(' ' || sec.name, '') FROM enrollments en
                 JOIN classes c ON c.id = en.class_id
                 LEFT JOIN sections sec ON sec.id = en.section_id
                 WHERE en.tenant_id = p.tenant_id AND en.student_id = p.student_id AND en.status = 'active'
                 ORDER BY en.enrolled_on DESC LIMIT 1), '')
             ELSE COALESCE((SELECT d.name FROM designations d WHERE d.id = e.designation_id), '') END)::text AS detail,
       COALESCE(p.role, '')::text AS role, p.consent_status, p.consent_at, COALESCE(p.consent_note, '')::text AS consent_note,
       COALESCE(u.full_name, '')::text AS consent_by_name
FROM event_participants p
LEFT JOIN students s ON s.id = p.student_id
LEFT JOIN employees e ON e.id = p.employee_id
LEFT JOIN users u ON u.id = p.consent_by
WHERE p.tenant_id = @tenant_id AND p.event_id = @event_id
ORDER BY (p.student_id IS NULL), name;

-- ── Budget ──

-- name: EvInsertExpense :exec
INSERT INTO event_expenses (id, tenant_id, event_id, description, amount_minor, spent_on, created_by)
VALUES (@id, @tenant_id, @event_id, @description, @amount_minor, @spent_on, sqlc.narg(created_by));

-- name: EvExpense :one
SELECT id, event_id FROM event_expenses WHERE tenant_id = @tenant_id AND id = @id;

-- name: EvDeleteExpense :exec
DELETE FROM event_expenses WHERE tenant_id = @tenant_id AND id = @id;

-- name: EvExpenses :many
SELECT x.id, x.description, x.amount_minor, x.spent_on, COALESCE(u.full_name, '')::text AS created_by_name, x.created_at
FROM event_expenses x
LEFT JOIN users u ON u.id = x.created_by
WHERE x.tenant_id = @tenant_id AND x.event_id = @event_id
ORDER BY x.spent_on, x.created_at;

-- ── Photos ──

-- name: EvInsertPhoto :exec
INSERT INTO event_photos (id, tenant_id, event_id, file_id, caption, shared, created_by)
VALUES (@id, @tenant_id, @event_id, @file_id, sqlc.narg(caption), @shared, sqlc.narg(created_by));

-- name: EvPhoto :one
SELECT id, event_id, file_id FROM event_photos WHERE tenant_id = @tenant_id AND id = @id;

-- name: EvUpdatePhoto :exec
UPDATE event_photos SET caption = sqlc.narg(caption), shared = @shared WHERE tenant_id = @tenant_id AND id = @id;

-- name: EvDeletePhoto :exec
DELETE FROM event_photos WHERE tenant_id = @tenant_id AND id = @id;

-- name: EvPhotos :many
SELECT ph.id, ph.file_id, COALESCE(ph.caption, '')::text AS caption, ph.shared, ph.created_at
FROM event_photos ph
WHERE ph.tenant_id = @tenant_id AND ph.event_id = @event_id AND (NOT @shared_only::bool OR ph.shared)
ORDER BY ph.created_at
LIMIT 300;

-- ── Families ──

-- name: EvStudentEvents :many
-- Events a student takes part in (not cancelled), newest first.
SELECT ev.id, ev.title, ev.type, COALESCE(ev.description, '')::text AS description, COALESCE(ev.venue, '')::text AS venue,
       ev.starts_at, ev.ends_at, ev.status, ev.requires_consent, COALESCE(ev.consent_note, '')::text AS consent_note,
       ev.consent_due, p.id AS participant_id, COALESCE(p.role, '')::text AS role, p.consent_status,
       COALESCE(p.consent_note, '')::text AS my_note,
       (SELECT count(*) FROM event_photos ph WHERE ph.tenant_id = ev.tenant_id AND ph.event_id = ev.id AND ph.shared)::int AS photo_count
FROM event_participants p
JOIN events ev ON ev.id = p.event_id
WHERE p.tenant_id = @tenant_id AND p.student_id = @student_id AND ev.status <> 'cancelled'
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR ev.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY ev.starts_at DESC
LIMIT 200;

-- name: EvStudentParticipant :one
SELECT p.id, p.consent_status, ev.status, ev.requires_consent, ev.starts_at, ev.branch_id
FROM event_participants p JOIN events ev ON ev.id = p.event_id
WHERE p.tenant_id = @tenant_id AND p.event_id = @event_id AND p.student_id = @student_id;
