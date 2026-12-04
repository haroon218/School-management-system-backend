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
