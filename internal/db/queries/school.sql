-- M02 School setup. Tenant tables (RLS); tenants is global, so every tenants query filters by id.

-- ── Profile ─────────────────────────────────────────────────────────────
-- name: GetSchoolProfile :one
SELECT t.id, t.slug, t.name, t.legal_name, t.status, t.country, t.currency, t.timezone, t.locale,
       t.brand_hue, t.logo_file_id, t.registration_no, t.affiliation, t.motto, t.contact, t.trial_ends_at,
       p.code AS plan_code, p.name AS plan_name, p.limits AS plan_limits
FROM tenants t JOIN plans p ON p.id = t.plan_id
WHERE t.id = @id AND t.deleted_at IS NULL;

-- name: UpdateSchoolProfile :exec
UPDATE tenants SET name = @name, legal_name = @legal_name, timezone = @timezone, locale = @locale,
    brand_hue = @brand_hue, logo_file_id = @logo_file_id, registration_no = @registration_no,
    affiliation = @affiliation, motto = @motto, contact = @contact
WHERE id = @id;

-- ── Branches ────────────────────────────────────────────────────────────
-- name: InsertBranch :exec
INSERT INTO branches (id, tenant_id, name, code, address, phone, email, is_main, created_by)
VALUES (@id, @tenant_id, @name, @code, @address, @phone, @email, @is_main, @created_by);

-- name: ListBranches :many
SELECT id, name, code, address, phone, email, is_main, status, created_at
FROM branches
WHERE tenant_id = @tenant_id AND deleted_at IS NULL
  AND (sqlc.narg(ids)::uuid[] IS NULL OR id = ANY(sqlc.narg(ids)::uuid[]))
ORDER BY is_main DESC, name;

-- name: GetBranch :one
SELECT id, name, code, address, phone, email, is_main, status, created_at
FROM branches WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: UpdateBranch :exec
UPDATE branches SET name = @name, code = @code, address = @address, phone = @phone, email = @email,
    status = @status, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: CountActiveBranches :one
SELECT count(*)::int FROM branches WHERE tenant_id = @tenant_id AND deleted_at IS NULL AND status = 'active';

-- ── Academic years & terms ──────────────────────────────────────────────
-- name: InsertAcademicYear :exec
INSERT INTO academic_years (id, tenant_id, branch_id, name, start_date, end_date, status, created_by)
VALUES (@id, @tenant_id, @branch_id, @name, @start_date, @end_date, @status, @created_by);

-- name: ListAcademicYears :many
SELECT id, branch_id, name, start_date, end_date, status, created_at
FROM academic_years
WHERE tenant_id = @tenant_id
  AND (sqlc.narg(branch_id)::uuid IS NULL OR branch_id = sqlc.narg(branch_id))
ORDER BY start_date DESC;

-- name: GetAcademicYear :one
SELECT id, branch_id, name, start_date, end_date, status, created_at
FROM academic_years WHERE tenant_id = @tenant_id AND id = @id;

-- name: GetActiveAcademicYear :one
SELECT id, branch_id, name, start_date, end_date, status, created_at
FROM academic_years WHERE tenant_id = @tenant_id AND branch_id = @branch_id AND status = 'active';

-- Years in the same branch whose dates overlap [start, end].
-- name: CountOverlappingYears :one
SELECT count(*)::int FROM academic_years
WHERE tenant_id = @tenant_id AND branch_id = @branch_id AND start_date <= @end_date AND end_date >= @start_date
  AND (sqlc.narg(exclude_id)::uuid IS NULL OR id <> sqlc.narg(exclude_id)::uuid);

-- name: UpdateAcademicYear :exec
UPDATE academic_years SET name = @name, start_date = @start_date, end_date = @end_date, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: SetAcademicYearStatus :exec
UPDATE academic_years SET status = @status, updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- name: ListTerms :many
SELECT id, academic_year_id, name, sequence, start_date, end_date
FROM terms WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id ORDER BY sequence;

-- name: DeleteTerms :exec
DELETE FROM terms WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id;

-- name: InsertTerm :exec
INSERT INTO terms (id, tenant_id, academic_year_id, name, sequence, start_date, end_date)
VALUES (@id, @tenant_id, @academic_year_id, @name, @sequence, @start_date, @end_date);

-- ── Settings ────────────────────────────────────────────────────────────
-- name: ListSettings :many
SELECT branch_id, key, value FROM settings
WHERE tenant_id = @tenant_id AND (branch_id IS NULL OR branch_id = sqlc.narg(branch_id)::uuid);

-- name: UpsertSetting :exec
INSERT INTO settings (id, tenant_id, branch_id, key, value, updated_by)
VALUES (@id, @tenant_id, @branch_id, @key, @value, @updated_by)
ON CONFLICT (tenant_id, branch_id, key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by;

-- name: DeleteSetting :execrows
DELETE FROM settings WHERE tenant_id = @tenant_id AND key = @key
  AND branch_id IS NOT DISTINCT FROM sqlc.narg(branch_id)::uuid;

-- ── Number sequences ────────────────────────────────────────────────────
-- name: InsertNumberSequence :exec
INSERT INTO number_sequences (id, tenant_id, branch_id, academic_year_id, kind, prefix, padding)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @kind, @prefix, @padding);

-- name: ListNumberSequences :many
SELECT s.id, s.branch_id, s.academic_year_id, s.kind, s.prefix, s.next_value, s.padding
FROM number_sequences s
WHERE s.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR s.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY s.branch_id NULLS FIRST, s.kind;

-- name: GetNumberSequence :one
SELECT id, branch_id, academic_year_id, kind, prefix, next_value, padding
FROM number_sequences WHERE tenant_id = @tenant_id AND id = @id;

-- name: UpdateNumberSequence :exec
UPDATE number_sequences SET prefix = @prefix, padding = @padding, next_value = @next_value
WHERE tenant_id = @tenant_id AND id = @id;

-- Takes the next number atomically. The most specific sequence wins: (branch, year) > (branch) > (tenant).
-- Runs inside the caller's business transaction, so a rollback returns the number (gap-free).
-- name: NextNumber :one
UPDATE number_sequences SET next_value = next_value + 1
WHERE id = (
    SELECT ns.id FROM number_sequences ns
    WHERE ns.tenant_id = @tenant_id AND ns.kind = @kind
      AND (ns.branch_id = sqlc.narg(branch_id)::uuid OR ns.branch_id IS NULL)
      AND (ns.academic_year_id = sqlc.narg(academic_year_id)::uuid OR ns.academic_year_id IS NULL)
    ORDER BY ns.academic_year_id NULLS LAST, ns.branch_id NULLS LAST
    LIMIT 1
)
RETURNING prefix, (next_value - 1)::bigint AS value, padding;

-- ── Calendar ────────────────────────────────────────────────────────────
-- Events overlapping [from, to] for a branch (incl. all-branch events), or all events when branch is NULL.
-- name: ListCalendarEvents :many
SELECT id, branch_id, academic_year_id, type, title, description, start_date, end_date, all_day, audience, is_working_day, created_at
FROM calendar_events
WHERE tenant_id = @tenant_id AND start_date <= @to_date AND end_date >= @from_date
  AND (sqlc.narg(branch_id)::uuid IS NULL OR branch_id IS NULL OR branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY start_date, title;

-- name: GetCalendarEvent :one
SELECT id, branch_id, academic_year_id, type, title, description, start_date, end_date, all_day, audience, is_working_day, created_at
FROM calendar_events WHERE tenant_id = @tenant_id AND id = @id;

-- name: InsertCalendarEvent :exec
INSERT INTO calendar_events (id, tenant_id, branch_id, academic_year_id, type, title, description, start_date, end_date,
                             all_day, audience, is_working_day, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @type, @title, @description, @start_date, @end_date,
        @all_day, @audience, @is_working_day, @created_by);

-- name: UpdateCalendarEvent :exec
UPDATE calendar_events SET branch_id = @branch_id, academic_year_id = @academic_year_id, type = @type, title = @title,
    description = @description, start_date = @start_date, end_date = @end_date, all_day = @all_day, audience = @audience,
    is_working_day = @is_working_day, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: DeleteCalendarEvent :exec
DELETE FROM calendar_events WHERE tenant_id = @tenant_id AND id = @id;

-- Non-working events (holidays, vacations) touching [from, to] for one branch.
-- name: ListClosuresWithTitle :many
SELECT start_date, end_date, title FROM calendar_events
WHERE tenant_id = @tenant_id AND NOT is_working_day AND start_date <= @to_date AND end_date >= @from_date
  AND (branch_id IS NULL OR branch_id = @branch_id);

-- name: ListWeeklyOffs :many
SELECT branch_id, weekday FROM weekly_offs
WHERE tenant_id = @tenant_id AND (sqlc.narg(branch_id)::uuid IS NULL OR branch_id = sqlc.narg(branch_id)::uuid)
ORDER BY branch_id, weekday;

-- name: DeleteWeeklyOffs :exec
DELETE FROM weekly_offs WHERE tenant_id = @tenant_id AND branch_id = @branch_id;

-- name: InsertWeeklyOff :exec
INSERT INTO weekly_offs (id, tenant_id, branch_id, weekday) VALUES (@id, @tenant_id, @branch_id, @weekday);

-- ── Buildings & rooms ───────────────────────────────────────────────────
-- name: ListBuildings :many
SELECT b.id, b.branch_id, b.name, b.floors,
       (SELECT count(*) FROM rooms r WHERE r.building_id = b.id AND r.deleted_at IS NULL)::int AS room_count
FROM buildings b
WHERE b.tenant_id = @tenant_id AND b.deleted_at IS NULL
  AND (sqlc.narg(branch_id)::uuid IS NULL OR b.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR b.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY b.name;

-- name: GetBuilding :one
SELECT b.id, b.branch_id, b.name, b.floors,
       (SELECT count(*) FROM rooms r WHERE r.building_id = b.id AND r.deleted_at IS NULL)::int AS room_count
FROM buildings b WHERE b.tenant_id = @tenant_id AND b.id = @id AND b.deleted_at IS NULL;

-- name: InsertBuilding :exec
INSERT INTO buildings (id, tenant_id, branch_id, name, floors, created_by)
VALUES (@id, @tenant_id, @branch_id, @name, @floors, @created_by);

-- name: UpdateBuilding :exec
UPDATE buildings SET name = @name, floors = @floors, updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- name: SoftDeleteBuilding :exec
UPDATE buildings SET deleted_at = now(), updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- name: ListRooms :many
SELECT r.id, r.branch_id, r.building_id, COALESCE(b.name, '')::text AS building_name, r.name, r.code, r.type, r.capacity
FROM rooms r LEFT JOIN buildings b ON b.id = r.building_id
WHERE r.tenant_id = @tenant_id AND r.deleted_at IS NULL
  AND (sqlc.narg(branch_id)::uuid IS NULL OR r.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR r.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(building_id)::uuid IS NULL OR r.building_id = sqlc.narg(building_id)::uuid)
  AND (sqlc.narg(type)::text IS NULL OR r.type = sqlc.narg(type)::text)
ORDER BY r.code;

-- name: GetRoom :one
SELECT r.id, r.branch_id, r.building_id, COALESCE(b.name, '')::text AS building_name, r.name, r.code, r.type, r.capacity
FROM rooms r LEFT JOIN buildings b ON b.id = r.building_id
WHERE r.tenant_id = @tenant_id AND r.id = @id AND r.deleted_at IS NULL;

-- name: InsertRoom :exec
INSERT INTO rooms (id, tenant_id, branch_id, building_id, name, code, type, capacity, created_by)
VALUES (@id, @tenant_id, @branch_id, @building_id, @name, @code, @type, @capacity, @created_by);

-- name: UpdateRoom :exec
UPDATE rooms SET building_id = @building_id, name = @name, code = @code, type = @type, capacity = @capacity, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: SoftDeleteRoom :exec
UPDATE rooms SET deleted_at = now(), updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- ── Departments & designations ──────────────────────────────────────────
-- name: ListDepartments :many
SELECT id, name, code, head_employee_id FROM departments
WHERE tenant_id = @tenant_id AND deleted_at IS NULL ORDER BY name;

-- name: GetDepartment :one
SELECT id, name, code, head_employee_id FROM departments WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: InsertDepartment :exec
INSERT INTO departments (id, tenant_id, name, code, created_by) VALUES (@id, @tenant_id, @name, @code, @created_by);

-- name: UpdateDepartment :exec
UPDATE departments SET name = @name, code = @code, updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- name: SoftDeleteDepartment :exec
UPDATE departments SET deleted_at = now(), updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- name: ListDesignations :many
SELECT id, name, code, is_teaching FROM designations
WHERE tenant_id = @tenant_id AND deleted_at IS NULL ORDER BY name;

-- name: GetDesignation :one
SELECT id, name, code, is_teaching FROM designations WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: InsertDesignation :exec
INSERT INTO designations (id, tenant_id, name, code, is_teaching, created_by)
VALUES (@id, @tenant_id, @name, @code, @is_teaching, @created_by);

-- name: UpdateDesignation :exec
UPDATE designations SET name = @name, code = @code, is_teaching = @is_teaching, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: SoftDeleteDesignation :exec
UPDATE designations SET deleted_at = now(), updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- name: ListSchoolEventsOnCalendar :many
-- Planned and completed school events (D068) shown read-only on the calendar, by their days in the school's zone (D069).
SELECT ev.id, ev.branch_id, ev.academic_year_id, ev.title, ev.description,
       (ev.starts_at AT TIME ZONE t.timezone)::date AS start_date, (ev.ends_at AT TIME ZONE t.timezone)::date AS end_date,
       ev.created_at
FROM events ev JOIN tenants t ON t.id = ev.tenant_id
WHERE ev.tenant_id = @tenant_id AND ev.status <> 'cancelled'
  AND (ev.starts_at AT TIME ZONE t.timezone)::date <= @to_date::date AND (ev.ends_at AT TIME ZONE t.timezone)::date >= @from_date::date
  AND (sqlc.narg(branch_id)::uuid IS NULL OR ev.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR ev.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY ev.starts_at;

-- 5.7 Subscription page: the school's subscription row and usage against its plan.
-- name: SchoolSubscription :one
SELECT t.status, t.trial_ends_at, t.timezone, p.code AS plan_code, p.name AS plan_name, p.price_monthly_minor,
       p.price_yearly_minor, p.currency::text AS plan_currency, p.limits AS plan_limits, p.features AS plan_features,
       COALESCE(s.billing_cycle, 'monthly')::text AS billing_cycle, COALESCE(s.status, '')::text AS subscription_status,
       s.current_period_end
FROM tenants t
JOIN plans p ON p.id = t.plan_id
LEFT JOIN LATERAL (
    SELECT sub.billing_cycle, sub.status, sub.current_period_end FROM subscriptions sub
    WHERE sub.tenant_id = t.id ORDER BY sub.created_at DESC LIMIT 1
) s ON true
WHERE t.id = @tenant_id::uuid AND t.deleted_at IS NULL;

-- name: SchoolUsage :one
SELECT
    (SELECT count(*) FROM students WHERE tenant_id = @tenant_id::uuid AND status = 'active' AND deleted_at IS NULL)::bigint AS students,
    (SELECT count(*) FROM branches WHERE tenant_id = @tenant_id::uuid AND status = 'active' AND deleted_at IS NULL)::bigint AS branches,
    (SELECT count(*) FROM employees WHERE tenant_id = @tenant_id::uuid AND status IN ('active', 'on_leave') AND deleted_at IS NULL)::bigint AS staff,
    (SELECT COALESCE(sum(size_bytes), 0) FROM files WHERE tenant_id = @tenant_id::uuid AND deleted_at IS NULL)::bigint AS storage_bytes,
    (SELECT COALESCE(sum(GREATEST(cost_units, 1)), 0) FROM notification_deliveries
     WHERE tenant_id = @tenant_id::uuid AND channel = 'sms' AND status <> 'failed' AND created_at >= @month_start::timestamptz)::bigint AS sms_this_month;

-- name: SchoolPublicPlans :many
SELECT code, name, price_monthly_minor, price_yearly_minor, currency::text AS currency, limits, features
FROM plans WHERE is_public ORDER BY sort, code;
