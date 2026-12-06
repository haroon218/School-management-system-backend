-- Fixed assets (M19, 4.14, D075).

-- name: AsRoom :one
SELECT branch_id FROM rooms WHERE tenant_id = @tenant_id AND id = @id;

-- name: AsEmployee :one
SELECT branch_id, status FROM employees WHERE tenant_id = @tenant_id AND id = @id;

-- name: AsInsert :exec
INSERT INTO assets (id, tenant_id, branch_id, asset_tag, name, category, serial_no, vendor_id, purchase_date, cost_minor,
                    salvage_minor, depreciation_method, useful_life_months, room_id, employee_id, status, notes, created_by)
VALUES (@id, @tenant_id, @branch_id, @asset_tag, @name, @category, sqlc.narg(serial_no), sqlc.narg(vendor_id), @purchase_date,
        @cost_minor, @salvage_minor, @depreciation_method, sqlc.narg(useful_life_months), sqlc.narg(room_id),
        sqlc.narg(employee_id), @status, sqlc.narg(notes), sqlc.narg(created_by));

-- name: AsUpdate :exec
UPDATE assets SET name = @name, category = @category, serial_no = sqlc.narg(serial_no), vendor_id = sqlc.narg(vendor_id),
    purchase_date = @purchase_date, cost_minor = @cost_minor, salvage_minor = @salvage_minor,
    depreciation_method = @depreciation_method, useful_life_months = sqlc.narg(useful_life_months), notes = sqlc.narg(notes)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AsLock :one
SELECT id, branch_id, status, purchase_date FROM assets WHERE tenant_id = @tenant_id AND id = @id FOR UPDATE;

-- name: AsSetPlace :exec
UPDATE assets SET status = @status, room_id = sqlc.narg(room_id), employee_id = sqlc.narg(employee_id)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AsDispose :exec
UPDATE assets SET status = 'disposed', disposed_on = @disposed_on, disposal_value_minor = sqlc.narg(disposal_value_minor),
    disposal_note = sqlc.narg(disposal_note), room_id = NULL, employee_id = NULL
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AsInsertMove :exec
INSERT INTO asset_moves (id, tenant_id, asset_id, moved_on, status, room_id, employee_id, note, created_by)
VALUES (@id, @tenant_id, @asset_id, @moved_on, @status, sqlc.narg(room_id), sqlc.narg(employee_id), sqlc.narg(note),
        sqlc.narg(created_by));

-- name: AsList :many
SELECT a.id, a.branch_id, b.name AS branch_name, a.asset_tag, a.name, a.category, COALESCE(a.serial_no, '')::text AS serial_no,
       a.vendor_id, COALESCE(v.name, '')::text AS vendor_name, a.purchase_date, a.cost_minor, a.salvage_minor,
       a.depreciation_method, a.useful_life_months, a.room_id, COALESCE(r.name, '')::text AS room_name, a.employee_id,
       COALESCE(e.full_name, '')::text AS employee_name, a.status, a.disposed_on, a.disposal_value_minor,
       COALESCE(a.disposal_note, '')::text AS disposal_note, COALESCE(a.notes, '')::text AS notes, a.created_at,
       (SELECT COALESCE(sum(d.amount_minor), 0) FROM asset_depreciation d WHERE d.asset_id = a.id)::bigint AS depreciated_minor,
       (SELECT max(d.month) FROM asset_depreciation d WHERE d.asset_id = a.id)::date AS last_month
FROM assets a
JOIN branches b ON b.id = a.branch_id
LEFT JOIN vendors v ON v.id = a.vendor_id
LEFT JOIN rooms r ON r.id = a.room_id
LEFT JOIN employees e ON e.id = a.employee_id
WHERE a.tenant_id = @tenant_id
  AND (sqlc.narg(id)::uuid IS NULL OR a.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(branch_id)::uuid IS NULL OR a.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(room_id)::uuid IS NULL OR a.room_id = sqlc.narg(room_id)::uuid)
  AND (sqlc.narg(employee_id)::uuid IS NULL OR a.employee_id = sqlc.narg(employee_id)::uuid)
  AND (@category::text = '' OR lower(a.category) = lower(@category))
  AND (@status::text = '' OR a.status = @status OR (@status = 'active' AND a.status <> 'disposed'))
  AND (@q::text = '' OR a.asset_tag ILIKE '%' || @q::text || '%' OR a.name ILIKE '%' || @q::text || '%'
       OR a.serial_no ILIKE '%' || @q::text || '%')
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR a.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY a.asset_tag
LIMIT 500;

-- name: AsCategories :many
SELECT DISTINCT category FROM assets WHERE tenant_id = @tenant_id ORDER BY category;

-- name: AsMoves :many
SELECT m.id, m.moved_on, m.status, COALESCE(r.name, '')::text AS room_name, COALESCE(e.full_name, '')::text AS employee_name,
       COALESCE(m.note, '')::text AS note, COALESCE(u.full_name, '')::text AS created_by_name, m.created_at
FROM asset_moves m
LEFT JOIN rooms r ON r.id = m.room_id
LEFT JOIN employees e ON e.id = m.employee_id
LEFT JOIN users u ON u.id = m.created_by
WHERE m.tenant_id = @tenant_id AND m.asset_id = @asset_id
ORDER BY m.created_at DESC;

-- name: AsDepreciationRows :many
SELECT month, amount_minor FROM asset_depreciation WHERE tenant_id = @tenant_id AND asset_id = @asset_id ORDER BY month;

-- name: AsHasDepreciation :one
SELECT EXISTS (SELECT 1 FROM asset_depreciation WHERE tenant_id = @tenant_id AND asset_id = @asset_id)::bool;

-- name: AsDepreciable :many
-- Straight-line assets at the caller's branches, locked, with what has been charged so far.
SELECT a.id, a.branch_id, a.purchase_date, a.cost_minor, a.salvage_minor, a.useful_life_months::int AS life, a.disposed_on,
       (SELECT COALESCE(sum(d.amount_minor), 0) FROM asset_depreciation d WHERE d.asset_id = a.id)::bigint AS charged,
       (SELECT count(*) FROM asset_depreciation d WHERE d.asset_id = a.id)::int AS months_done
FROM assets a
WHERE a.tenant_id = @tenant_id AND a.depreciation_method = 'straight_line'
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR a.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY a.id
FOR UPDATE OF a;

-- name: AsInsertDepreciation :exec
INSERT INTO asset_depreciation (id, tenant_id, asset_id, month, amount_minor, created_by)
VALUES (@id, @tenant_id, @asset_id, @month, @amount_minor, sqlc.narg(created_by));
