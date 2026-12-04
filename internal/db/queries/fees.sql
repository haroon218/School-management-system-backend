-- M07 Fees & Billing.

-- ── Lookups in other modules' tables (read-only, D022) ─────────────────

-- name: FeesYear :one
SELECT branch_id, status, start_date, end_date FROM academic_years WHERE tenant_id = @tenant_id AND id = @id;

-- name: FeesClassBranch :one
SELECT branch_id FROM classes WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: FeesTermCount :one
SELECT count(*)::int FROM terms WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id;

-- ── Fee heads ──────────────────────────────────────────────────────────

-- name: ListFeeHeads :many
SELECT id, name, code, frequency, is_refundable, is_taxable, gl_account_id, sort, created_at, updated_at
FROM fee_heads WHERE tenant_id = @tenant_id AND deleted_at IS NULL
ORDER BY sort, name;

-- name: GetFeeHead :one
SELECT id, name, code, frequency, is_refundable, is_taxable, gl_account_id, sort, created_at, updated_at
FROM fee_heads WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: InsertFeeHead :exec
INSERT INTO fee_heads (id, tenant_id, name, code, frequency, is_refundable, is_taxable, gl_account_id, sort, created_by)
VALUES (@id, @tenant_id, @name, @code, @frequency, @is_refundable, @is_taxable, sqlc.narg(gl_account_id), @sort, @created_by);

-- name: UpdateFeeHead :exec
UPDATE fee_heads
SET name = @name, code = @code, frequency = @frequency, is_refundable = @is_refundable, is_taxable = @is_taxable,
    gl_account_id = sqlc.narg(gl_account_id), sort = @sort, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: DeleteFeeHead :exec
UPDATE fee_heads SET deleted_at = now(), updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- name: FeeHeadInUse :one
SELECT EXISTS (SELECT 1 FROM fee_structure_lines WHERE tenant_id = @tenant_id AND fee_head_id = @id);

-- ── Fee structures ─────────────────────────────────────────────────────

-- name: ListFeeStructures :many
SELECT fs.id, fs.branch_id, fs.academic_year_id, fs.class_id, c.name AS class_name, fs.student_category, fs.name,
       fs.is_active, fs.created_at, fs.updated_at,
       (SELECT count(*) FROM fee_structure_lines l WHERE l.fee_structure_id = fs.id)::int AS line_count
FROM fee_structures fs
JOIN classes c ON c.id = fs.class_id
WHERE fs.tenant_id = @tenant_id
  AND (sqlc.narg(branch_id)::uuid IS NULL OR fs.branch_id = sqlc.narg(branch_id))
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR fs.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR fs.academic_year_id = sqlc.narg(academic_year_id))
  AND (sqlc.narg(class_id)::uuid IS NULL OR fs.class_id = sqlc.narg(class_id))
ORDER BY c.sort, c.name, fs.student_category NULLS FIRST;

-- name: GetFeeStructure :one
SELECT fs.id, fs.branch_id, fs.academic_year_id, fs.class_id, c.name AS class_name, fs.student_category, fs.name,
       fs.is_active, fs.created_at, fs.updated_at
FROM fee_structures fs JOIN classes c ON c.id = fs.class_id
WHERE fs.tenant_id = @tenant_id AND fs.id = @id;

-- name: InsertFeeStructure :exec
INSERT INTO fee_structures (id, tenant_id, branch_id, academic_year_id, class_id, student_category, name, is_active, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @class_id, sqlc.narg(student_category), @name, @is_active, @created_by);

-- name: UpdateFeeStructure :exec
UPDATE fee_structures SET name = @name, student_category = sqlc.narg(student_category), is_active = @is_active, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: DeleteFeeStructure :exec
DELETE FROM fee_structures WHERE tenant_id = @tenant_id AND id = @id;

-- name: ListFeeStructureLines :many
SELECT l.id, l.fee_head_id, h.name AS fee_head_name, h.code AS fee_head_code, l.amount_minor, l.frequency,
       l.applicable_months, l.due_day, l.sort
FROM fee_structure_lines l JOIN fee_heads h ON h.id = l.fee_head_id
WHERE l.tenant_id = @tenant_id AND l.fee_structure_id = @fee_structure_id
ORDER BY l.sort, h.sort, h.name;

-- name: UpsertFeeStructureLine :exec
INSERT INTO fee_structure_lines (id, tenant_id, fee_structure_id, fee_head_id, amount_minor, frequency, applicable_months, due_day, sort)
VALUES (@id, @tenant_id, @fee_structure_id, @fee_head_id, @amount_minor, @frequency, sqlc.narg(applicable_months), sqlc.narg(due_day), @sort)
ON CONFLICT (fee_structure_id, fee_head_id) DO UPDATE
SET amount_minor = EXCLUDED.amount_minor, frequency = EXCLUDED.frequency,
    applicable_months = EXCLUDED.applicable_months, due_day = EXCLUDED.due_day, sort = EXCLUDED.sort;

-- name: DeleteFeeStructureLinesExcept :exec
DELETE FROM fee_structure_lines
WHERE tenant_id = @tenant_id AND fee_structure_id = @fee_structure_id AND NOT (fee_head_id = ANY(@keep_head_ids::uuid[]));

-- name: ActiveFeeHeadIDs :many
SELECT id FROM fee_heads WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]) AND deleted_at IS NULL;

-- ── Installment plans ──────────────────────────────────────────────────

-- name: ListInstallmentPlans :many
SELECT id, fee_structure_id, name, installments, is_default, created_at, updated_at
FROM installment_plans WHERE tenant_id = @tenant_id AND fee_structure_id = @fee_structure_id
ORDER BY is_default DESC, name;

-- name: GetInstallmentPlan :one
SELECT id, fee_structure_id, name, installments, is_default, created_at, updated_at
FROM installment_plans WHERE tenant_id = @tenant_id AND id = @id;

-- name: InsertInstallmentPlan :exec
INSERT INTO installment_plans (id, tenant_id, fee_structure_id, name, installments, is_default, created_by)
VALUES (@id, @tenant_id, @fee_structure_id, @name, @installments, @is_default, @created_by);

-- name: UpdateInstallmentPlan :exec
UPDATE installment_plans SET name = @name, installments = @installments, is_default = @is_default, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ClearDefaultInstallmentPlan :exec
UPDATE installment_plans SET is_default = false
WHERE tenant_id = @tenant_id AND fee_structure_id = @fee_structure_id AND is_default AND id <> @keep_id;

-- name: DeleteInstallmentPlan :exec
DELETE FROM installment_plans WHERE tenant_id = @tenant_id AND id = @id;
