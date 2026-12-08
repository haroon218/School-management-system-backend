-- Custom field definitions (6.1, D093).

-- name: CfList :many
SELECT * FROM custom_field_defs
WHERE tenant_id = @tenant_id AND (sqlc.narg(entity)::text IS NULL OR entity = sqlc.narg(entity)::text)
  AND (@include_inactive::boolean OR is_active)
ORDER BY entity, sort_order, created_at;

-- name: CfDefs :many
-- Every definition of one entity (active or not), for validating and showing values.
SELECT key, label, type, options, required, is_active, in_list
FROM custom_field_defs
WHERE tenant_id = @tenant_id AND entity = @entity
ORDER BY sort_order, created_at;

-- name: CfGet :one
SELECT * FROM custom_field_defs WHERE tenant_id = @tenant_id AND id = @id;

-- name: CfCount :one
SELECT count(*)::int AS n, coalesce(max(sort_order), 0)::int AS max_order
FROM custom_field_defs WHERE tenant_id = @tenant_id AND entity = @entity;

-- name: CfCreate :one
INSERT INTO custom_field_defs (id, tenant_id, entity, key, label, type, options, required, help, in_list,
                               sort_order, is_active, created_by, updated_by)
VALUES (@id, @tenant_id, @entity, @key, @label, @type, @options, @required, @help, @in_list,
        @sort_order, @is_active, @created_by, @created_by)
RETURNING *;

-- name: CfUpdate :one
UPDATE custom_field_defs
SET label = @label, options = @options, required = @required, help = @help, in_list = @in_list,
    is_active = @is_active, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id
RETURNING *;

-- name: CfSetOrder :exec
UPDATE custom_field_defs SET sort_order = @sort_order
WHERE tenant_id = @tenant_id AND id = @id AND entity = @entity;

-- name: CfDelete :exec
DELETE FROM custom_field_defs WHERE tenant_id = @tenant_id AND id = @id;

-- name: CfInUse :one
-- How many records hold a value for the field (any entity table).
SELECT CASE @entity::text
  WHEN 'student'  THEN (SELECT count(*) FROM students  s WHERE s.tenant_id = @tenant_id AND s.custom_fields ? @key::text)
  WHEN 'guardian' THEN (SELECT count(*) FROM guardians g WHERE g.tenant_id = @tenant_id AND g.custom_fields ? @key::text)
  ELSE                 (SELECT count(*) FROM employees e WHERE e.tenant_id = @tenant_id AND e.custom_fields ? @key::text)
END::int AS n;
