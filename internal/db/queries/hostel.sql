-- Hostel (M18, 4.11a, D070).

-- name: HsTenantZone :one
SELECT timezone FROM tenants WHERE id = @id;

-- name: HsHostels :many
-- Hostels with their rooms, beds and beds taken on a day.
SELECT h.id, h.branch_id, b.name AS branch_name, h.name, h.type, h.warden_employee_id,
       COALESCE(w.full_name, '')::text AS warden_name, COALESCE(w.phone, '')::text AS warden_phone,
       COALESCE(h.phone, '')::text AS phone, COALESCE(h.address, '')::text AS address, COALESCE(h.notes, '')::text AS notes,
       (h.archived_at IS NULL)::bool AS active, h.created_at,
       (SELECT count(*) FROM hostel_rooms r WHERE r.hostel_id = h.id AND r.archived_at IS NULL)::int AS rooms,
       (SELECT COALESCE(sum(r.capacity), 0) FROM hostel_rooms r WHERE r.hostel_id = h.id AND r.archived_at IS NULL)::int AS beds,
       (SELECT count(*) FROM hostel_allocations a WHERE a.hostel_id = h.id
          AND a.from_date <= @day::date AND COALESCE(a.to_date, 'infinity'::date) >= @day::date)::int AS occupied
FROM hostels h
JOIN branches b ON b.id = h.branch_id
LEFT JOIN employees w ON w.id = h.warden_employee_id
WHERE h.tenant_id = @tenant_id
  AND (sqlc.narg(id)::uuid IS NULL OR h.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(branch_id)::uuid IS NULL OR h.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR h.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (@include_archived::bool OR h.archived_at IS NULL)
ORDER BY h.archived_at IS NOT NULL, h.name;

-- name: HsNameTaken :one
SELECT EXISTS (SELECT 1 FROM hostels WHERE tenant_id = @tenant_id AND branch_id = @branch_id AND lower(name) = lower(@name)
               AND id <> sqlc.narg(except_id)::uuid IS NOT FALSE)::bool;

-- name: HsWarden :one
-- A current employee of the branch.
SELECT id FROM employees
WHERE tenant_id = @tenant_id AND id = @id AND branch_id = @branch_id AND status IN ('active','on_leave') AND deleted_at IS NULL;

-- name: HsInsertHostel :exec
INSERT INTO hostels (id, tenant_id, branch_id, name, type, warden_employee_id, phone, address, notes, created_by)
VALUES (@id, @tenant_id, @branch_id, @name, @type, sqlc.narg(warden_employee_id), sqlc.narg(phone), sqlc.narg(address),
        sqlc.narg(notes), sqlc.narg(created_by));

-- name: HsUpdateHostel :exec
UPDATE hostels SET name = @name, type = @type, warden_employee_id = sqlc.narg(warden_employee_id), phone = sqlc.narg(phone),
       address = sqlc.narg(address), notes = sqlc.narg(notes),
       archived_at = CASE WHEN @active::bool THEN NULL ELSE COALESCE(archived_at, now()) END
WHERE tenant_id = @tenant_id AND id = @id;

-- name: HsHostelUsed :one
SELECT EXISTS (SELECT 1 FROM hostel_allocations WHERE tenant_id = @tenant_id AND hostel_id = @id)::bool;

-- name: HsHostelHasStudents :one
-- Whether any allocation is current or still to come.
SELECT EXISTS (SELECT 1 FROM hostel_allocations WHERE tenant_id = @tenant_id AND hostel_id = @id
               AND COALESCE(to_date, 'infinity'::date) >= @day::date)::bool;

-- name: HsHostelGenders :one
-- Genders of students placed (now or later) in a hostel, to check a type change.
SELECT COALESCE(array_agg(DISTINCT s.gender), '{}')::text[]
FROM hostel_allocations a JOIN students s ON s.id = a.student_id
WHERE a.tenant_id = @tenant_id AND a.hostel_id = @id AND COALESCE(a.to_date, 'infinity'::date) >= @day::date;

-- name: HsDeleteHostel :exec
DELETE FROM hostels WHERE tenant_id = @tenant_id AND id = @id;

-- name: HsRooms :many
-- A hostel's rooms (or one room) with the beds taken on a day.
SELECT r.id, r.hostel_id, r.floor, r.room_no, r.capacity, r.fee_minor, COALESCE(r.notes, '')::text AS notes,
       (r.archived_at IS NULL)::bool AS active,
       (SELECT count(*) FROM hostel_allocations a WHERE a.room_id = r.id
          AND a.from_date <= @day::date AND COALESCE(a.to_date, 'infinity'::date) >= @day::date)::int AS occupied
FROM hostel_rooms r
WHERE r.tenant_id = @tenant_id
  AND (sqlc.narg(hostel_id)::uuid IS NULL OR r.hostel_id = sqlc.narg(hostel_id)::uuid)
  AND (sqlc.narg(id)::uuid IS NULL OR r.id = sqlc.narg(id)::uuid)
ORDER BY r.archived_at IS NOT NULL, length(r.room_no), r.room_no;

-- name: HsRoom :one
-- A room with its hostel, for checks.
SELECT r.id, r.hostel_id, r.capacity, r.fee_minor, r.room_no, (r.archived_at IS NULL)::bool AS active,
       h.branch_id, h.type AS hostel_type, h.name AS hostel_name, (h.archived_at IS NULL)::bool AS hostel_active
FROM hostel_rooms r JOIN hostels h ON h.id = r.hostel_id
WHERE r.tenant_id = @tenant_id AND r.id = @id;

-- name: HsRoomTaken :one
SELECT EXISTS (SELECT 1 FROM hostel_rooms WHERE tenant_id = @tenant_id AND hostel_id = @hostel_id
               AND lower(room_no) = lower(@room_no) AND id <> sqlc.narg(except_id)::uuid IS NOT FALSE)::bool;

-- name: HsInsertRoom :exec
INSERT INTO hostel_rooms (id, tenant_id, hostel_id, floor, room_no, capacity, fee_minor, notes)
VALUES (@id, @tenant_id, @hostel_id, @floor, @room_no, @capacity, @fee_minor, sqlc.narg(notes));

-- name: HsUpdateRoom :exec
UPDATE hostel_rooms SET floor = @floor, room_no = @room_no, capacity = @capacity, fee_minor = @fee_minor, notes = sqlc.narg(notes),
       archived_at = CASE WHEN @active::bool THEN NULL ELSE COALESCE(archived_at, now()) END
WHERE tenant_id = @tenant_id AND id = @id;

-- name: HsRoomTopBed :one
-- The highest bed number in use now or later (0 = none), so capacity can't drop below it.
SELECT COALESCE(max(bed_no), 0)::int FROM hostel_allocations
WHERE tenant_id = @tenant_id AND room_id = @id AND COALESCE(to_date, 'infinity'::date) >= @day::date;

-- name: HsRoomUsed :one
SELECT EXISTS (SELECT 1 FROM hostel_allocations WHERE tenant_id = @tenant_id AND room_id = @id)::bool;

-- name: HsDeleteRoom :exec
DELETE FROM hostel_rooms WHERE tenant_id = @tenant_id AND id = @id;

-- name: HsBedsBusy :many
-- Beds of a room taken on any day of [from, to] (to NULL = open-ended), except one allocation.
SELECT DISTINCT bed_no FROM hostel_allocations
WHERE tenant_id = @tenant_id AND room_id = @room_id AND id <> sqlc.narg(except_id)::uuid IS NOT FALSE
  AND from_date <= COALESCE(sqlc.narg(to_date)::date, 'infinity'::date) AND COALESCE(to_date, 'infinity'::date) >= @from_date
ORDER BY bed_no;

-- name: HsLockRoom :exec
SELECT id FROM hostel_rooms WHERE tenant_id = @tenant_id AND id = @id FOR UPDATE;

-- name: HsOverlapping :one
-- Whether the student already has a bed (in the year) on any day of [from, to].
SELECT EXISTS (SELECT 1 FROM hostel_allocations
               WHERE tenant_id = @tenant_id AND student_id = @student_id AND academic_year_id = @academic_year_id
                 AND id <> sqlc.narg(except_id)::uuid IS NOT FALSE
                 AND from_date <= COALESCE(sqlc.narg(to_date)::date, 'infinity'::date)
                 AND COALESCE(to_date, 'infinity'::date) >= @from_date)::bool;

-- name: HsYear :one
SELECT id, branch_id, status, start_date, end_date FROM academic_years WHERE tenant_id = @tenant_id AND id = @id;

-- name: HsEnrollment :one
-- The student's active enrollment in the year, with their gender.
SELECT s.id AS student_id, s.gender, c.branch_id
FROM enrollments e
JOIN students s ON s.id = e.student_id AND s.deleted_at IS NULL
JOIN classes c ON c.id = e.class_id
WHERE e.tenant_id = @tenant_id AND e.student_id = @student_id AND e.academic_year_id = @academic_year_id AND e.status = 'active';

-- name: HsEnsureHostelHead :exec
INSERT INTO fee_heads (id, tenant_id, name, code, frequency, sort, created_by)
VALUES (@id, @tenant_id, 'Hostel', 'HOSTEL', 'monthly', 810, @created_by)
ON CONFLICT (tenant_id, code) WHERE deleted_at IS NULL DO NOTHING;

-- name: HsInsertAllocation :exec
INSERT INTO hostel_allocations (id, tenant_id, branch_id, academic_year_id, student_id, hostel_id, room_id, bed_no, from_date,
                                to_date, notes, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @student_id, @hostel_id, @room_id, @bed_no, @from_date,
        sqlc.narg(to_date), sqlc.narg(notes), sqlc.narg(created_by));

-- name: HsEndAllocation :exec
UPDATE hostel_allocations SET to_date = @to_date WHERE tenant_id = @tenant_id AND id = @id;

-- name: HsDeleteAllocation :exec
DELETE FROM hostel_allocations WHERE tenant_id = @tenant_id AND id = @id;

-- name: HsAllocations :many
SELECT a.id, a.branch_id, a.academic_year_id, a.student_id, s.full_name, s.admission_no, s.gender,
       COALESCE((SELECT c.name || COALESCE(' ' || sec.name, '') FROM enrollments e JOIN classes c ON c.id = e.class_id
                 LEFT JOIN sections sec ON sec.id = e.section_id
                 WHERE e.student_id = a.student_id AND e.academic_year_id = a.academic_year_id
                 ORDER BY e.status = 'active' DESC LIMIT 1), '')::text AS class_name,
       a.hostel_id, h.name AS hostel_name, a.room_id, r.room_no, r.floor, a.bed_no, r.fee_minor,
       a.from_date, a.to_date, COALESCE(a.notes, '')::text AS notes, a.created_at
FROM hostel_allocations a
JOIN students s ON s.id = a.student_id
JOIN hostels h ON h.id = a.hostel_id
JOIN hostel_rooms r ON r.id = a.room_id
WHERE a.tenant_id = @tenant_id
  AND (sqlc.narg(id)::uuid IS NULL OR a.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR a.academic_year_id = sqlc.narg(academic_year_id)::uuid)
  AND (sqlc.narg(hostel_id)::uuid IS NULL OR a.hostel_id = sqlc.narg(hostel_id)::uuid)
  AND (sqlc.narg(room_id)::uuid IS NULL OR a.room_id = sqlc.narg(room_id)::uuid)
  AND (sqlc.narg(student_id)::uuid IS NULL OR a.student_id = sqlc.narg(student_id)::uuid)
  AND (sqlc.narg(active_on)::date IS NULL OR (a.from_date <= sqlc.narg(active_on)::date
       AND COALESCE(a.to_date, 'infinity'::date) >= sqlc.narg(active_on)::date))
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR a.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (@q::text = '' OR s.full_name ILIKE '%' || @q || '%' OR s.admission_no ILIKE '%' || @q || '%')
ORDER BY h.name, length(r.room_no), r.room_no, a.bed_no, a.from_date;

-- name: HsGuardianOf :one
SELECT EXISTS (SELECT 1 FROM student_guardians sg JOIN guardians g ON g.id = sg.guardian_id
               JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id AND m.status = 'active'
               WHERE sg.tenant_id = @tenant_id AND sg.student_id = @student_id AND g.user_id = @user_id)::bool;

-- name: HsMyHostel :many
-- A child's hostel stays that are current or upcoming, with the warden to contact.
SELECT a.id, h.name AS hostel_name, COALESCE(h.phone, '')::text AS hostel_phone, COALESCE(h.address, '')::text AS address,
       r.room_no, r.floor, a.bed_no, a.from_date, a.to_date, COALESCE(w.full_name, '')::text AS warden_name,
       COALESCE(w.phone, '')::text AS warden_phone
FROM hostel_allocations a
JOIN hostels h ON h.id = a.hostel_id
JOIN hostel_rooms r ON r.id = a.room_id
LEFT JOIN employees w ON w.id = h.warden_employee_id
WHERE a.tenant_id = @tenant_id AND a.student_id = @student_id AND COALESCE(a.to_date, 'infinity'::date) >= @day::date
ORDER BY a.from_date;
