-- M24 imports (student CSV import lives in the students module for now).

-- name: InsertImport :exec
INSERT INTO imports (id, tenant_id, entity, branch_id, academic_year_id, file_name, mapping, options, rows, total_rows, created_by)
VALUES (@id, @tenant_id, @entity, @branch_id, sqlc.narg(academic_year_id), sqlc.narg(file_name), @mapping, @options, @rows, @total_rows, @created_by);

-- name: GetImport :one
SELECT id, entity, branch_id, academic_year_id, file_name, mapping, options, status, total_rows, error_rows,
       committed_rows, errors, failure, created_by, created_at, updated_at, finished_at
FROM imports WHERE tenant_id = @tenant_id AND id = @id;

-- name: GetImportRows :one
SELECT rows FROM imports WHERE tenant_id = @tenant_id AND id = @id;

-- name: ListImports :many
SELECT id, entity, branch_id, academic_year_id, file_name, mapping, options, status, total_rows, error_rows,
       committed_rows, errors, failure, created_by, created_at, updated_at, finished_at
FROM imports
WHERE tenant_id = @tenant_id AND entity = @entity
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY created_at DESC
LIMIT 50;

-- name: MoveImportStatus :execrows
-- Moves an import from one status to the next; 0 rows means it wasn't in `from` (a concurrent or stale request).
UPDATE imports SET status = @to_status, updated_by = sqlc.narg(updated_by)
WHERE tenant_id = @tenant_id AND id = @id AND status = @from_status;

-- name: FinishImportStep :exec
UPDATE imports
SET status = @status, error_rows = @error_rows, committed_rows = @committed_rows, errors = @errors,
    failure = sqlc.narg(failure), finished_at = sqlc.narg(finished_at)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ImportClasses :many
SELECT id, name, code FROM classes WHERE tenant_id = @tenant_id AND branch_id = @branch_id AND deleted_at IS NULL;

-- name: ImportSections :many
SELECT id, class_id, name FROM sections WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id;

-- name: ImportGuardiansByPhone :many
SELECT id, phone FROM guardians WHERE tenant_id = @tenant_id AND phone = ANY(@phones::text[]) AND deleted_at IS NULL;
