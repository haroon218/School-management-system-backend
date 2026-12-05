-- Inventory (M19, 4.12a, D072). Quantities are numeric(12,3), read and written as float8.

-- name: IvCategories :many
SELECT c.id, c.name, c.active,
       (SELECT count(*) FROM inventory_items i WHERE i.category_id = c.id AND i.active)::int AS items
FROM inventory_categories c
WHERE c.tenant_id = @tenant_id AND (@include_archived::bool OR c.active)
ORDER BY c.active DESC, lower(c.name);

-- name: IvCategoryExists :one
SELECT EXISTS (SELECT 1 FROM inventory_categories WHERE tenant_id = @tenant_id AND id = @id)::bool;

-- name: IvInsertCategory :exec
INSERT INTO inventory_categories (id, tenant_id, name) VALUES (@id, @tenant_id, @name);

-- name: IvUpdateCategory :execrows
UPDATE inventory_categories SET name = @name, active = @active WHERE tenant_id = @tenant_id AND id = @id;

-- name: IvDeleteCategory :execrows
DELETE FROM inventory_categories c WHERE c.tenant_id = @tenant_id AND c.id = @id
  AND NOT EXISTS (SELECT 1 FROM inventory_items i WHERE i.category_id = c.id);

-- name: IvUnits :many
SELECT u.id, u.name, u.symbol, u.decimals,
       (SELECT count(*) FROM inventory_items i WHERE i.unit_id = u.id)::int AS items
FROM inventory_units u WHERE u.tenant_id = @tenant_id ORDER BY lower(u.name);

-- name: IvInsertUnit :exec
INSERT INTO inventory_units (id, tenant_id, name, symbol, decimals) VALUES (@id, @tenant_id, @name, @symbol, @decimals);

-- name: IvUpdateUnit :execrows
UPDATE inventory_units SET name = @name, symbol = @symbol, decimals = @decimals WHERE tenant_id = @tenant_id AND id = @id;

-- name: IvUnitHasFractions :one
-- Whether stock of any item in this unit has a fractional quantity (then decimals can't be turned off).
SELECT EXISTS (SELECT 1 FROM stock_movements m JOIN inventory_items i ON i.id = m.item_id
               WHERE m.tenant_id = @tenant_id AND i.unit_id = @unit_id AND m.qty <> trunc(m.qty))::bool;

-- name: IvDeleteUnit :execrows
DELETE FROM inventory_units u WHERE u.tenant_id = @tenant_id AND u.id = @id
  AND NOT EXISTS (SELECT 1 FROM inventory_items i WHERE i.unit_id = u.id);

-- name: IvUnit :one
SELECT id, name, symbol, decimals FROM inventory_units WHERE tenant_id = @tenant_id AND id = @id;

-- name: IvItems :many
-- Items with their stock across the stores the caller can see.
SELECT i.id, i.category_id, COALESCE(c.name, '')::text AS category_name, i.unit_id, u.name AS unit_name, u.symbol AS unit_symbol,
       u.decimals, i.name, COALESCE(i.sku, '')::text AS sku, COALESCE(i.description, '')::text AS description,
       COALESCE(i.reorder_level, 0)::float8 AS reorder_level, (i.reorder_level IS NOT NULL)::bool AS has_reorder,
       i.is_saleable, i.sale_price_minor, i.active,
       COALESCE(st.qty, 0)::float8 AS qty, COALESCE(st.value_minor, 0)::bigint AS value_minor, i.created_at
FROM inventory_items i
JOIN inventory_units u ON u.id = i.unit_id
LEFT JOIN inventory_categories c ON c.id = i.category_id
LEFT JOIN LATERAL (
    SELECT sum(b.qty) AS qty, sum(b.value_minor) AS value_minor
    FROM stock_balances b JOIN inventory_stores s ON s.id = b.store_id
    WHERE b.item_id = i.id
      AND (sqlc.narg(store_id)::uuid IS NULL OR b.store_id = sqlc.narg(store_id)::uuid)
      AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR s.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
) st ON true
WHERE i.tenant_id = @tenant_id
  AND (sqlc.narg(id)::uuid IS NULL OR i.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(category_id)::uuid IS NULL OR i.category_id = sqlc.narg(category_id)::uuid)
  AND (@include_archived::bool OR i.active)
  AND (NOT @saleable::bool OR i.is_saleable)
  AND (@q::text = '' OR i.name ILIKE '%' || @q::text || '%' OR i.sku ILIKE '%' || @q::text || '%')
  AND (NOT @low::bool OR i.reorder_level IS NOT NULL AND COALESCE(st.qty, 0) <= i.reorder_level)
ORDER BY i.active DESC, lower(i.name)
LIMIT 500;

-- name: IvInsertItem :exec
INSERT INTO inventory_items (id, tenant_id, category_id, unit_id, name, sku, description, reorder_level, is_saleable,
                             sale_price_minor, created_by)
VALUES (@id, @tenant_id, sqlc.narg(category_id), @unit_id, @name, sqlc.narg(sku), sqlc.narg(description),
        sqlc.narg(reorder_level)::float8::numeric(12,3), @is_saleable, sqlc.narg(sale_price_minor), sqlc.narg(created_by));

-- name: IvUpdateItem :execrows
UPDATE inventory_items SET category_id = sqlc.narg(category_id), unit_id = @unit_id, name = @name, sku = sqlc.narg(sku),
       description = sqlc.narg(description), reorder_level = sqlc.narg(reorder_level)::float8::numeric(12,3),
       is_saleable = @is_saleable, sale_price_minor = sqlc.narg(sale_price_minor), active = @active
WHERE tenant_id = @tenant_id AND id = @id;

-- name: IvItemMoved :one
SELECT EXISTS (SELECT 1 FROM stock_movements WHERE tenant_id = @tenant_id AND item_id = @item_id)::bool;

-- name: IvItemInStock :one
SELECT EXISTS (SELECT 1 FROM stock_balances WHERE tenant_id = @tenant_id AND item_id = @item_id AND qty > 0)::bool;

-- name: IvDeleteItem :exec
DELETE FROM inventory_items WHERE tenant_id = @tenant_id AND id = @id;

-- name: IvStores :many
SELECT s.id, s.branch_id, b.name AS branch_name, s.name, COALESCE(s.location, '')::text AS location, s.keeper_employee_id,
       COALESCE(e.full_name, '')::text AS keeper_name, s.active,
       (SELECT count(*) FROM stock_balances x WHERE x.store_id = s.id AND x.qty > 0)::int AS items,
       (SELECT COALESCE(sum(x.value_minor), 0) FROM stock_balances x WHERE x.store_id = s.id)::bigint AS value_minor
FROM inventory_stores s
JOIN branches b ON b.id = s.branch_id
LEFT JOIN employees e ON e.id = s.keeper_employee_id
WHERE s.tenant_id = @tenant_id
  AND (sqlc.narg(id)::uuid IS NULL OR s.id = sqlc.narg(id)::uuid)
  AND (@include_archived::bool OR s.active)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR s.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY s.active DESC, b.name, lower(s.name);

-- name: IvInsertStore :exec
INSERT INTO inventory_stores (id, tenant_id, branch_id, name, location, keeper_employee_id)
VALUES (@id, @tenant_id, @branch_id, @name, sqlc.narg(location), sqlc.narg(keeper_employee_id));

-- name: IvUpdateStore :execrows
UPDATE inventory_stores SET name = @name, location = sqlc.narg(location), keeper_employee_id = sqlc.narg(keeper_employee_id),
       active = @active
WHERE tenant_id = @tenant_id AND id = @id;

-- name: IvStoreMoved :one
SELECT EXISTS (SELECT 1 FROM stock_movements WHERE tenant_id = @tenant_id AND store_id = @store_id)::bool;

-- name: IvStoreHasStock :one
SELECT EXISTS (SELECT 1 FROM stock_balances WHERE tenant_id = @tenant_id AND store_id = @store_id AND qty > 0)::bool;

-- name: IvDeleteStore :exec
DELETE FROM inventory_stores WHERE tenant_id = @tenant_id AND id = @id;

-- name: IvKeeper :one
SELECT branch_id, status FROM employees WHERE tenant_id = @tenant_id AND id = @id;

-- name: IvEnsureBalance :exec
INSERT INTO stock_balances (id, tenant_id, store_id, item_id) VALUES (@id, @tenant_id, @store_id, @item_id)
ON CONFLICT (store_id, item_id) DO NOTHING;

-- name: IvLockBalance :one
SELECT qty::float8 AS qty, value_minor FROM stock_balances
WHERE tenant_id = @tenant_id AND store_id = @store_id AND item_id = @item_id FOR UPDATE;

-- name: IvSetBalance :exec
UPDATE stock_balances SET qty = (@qty::float8)::numeric(12,3), value_minor = @value_minor
WHERE tenant_id = @tenant_id AND store_id = @store_id AND item_id = @item_id;

-- name: IvInsertEntry :exec
INSERT INTO stock_entries (id, tenant_id, branch_id, entry_no, type, store_id, to_store_id, entry_date, issued_to_employee_id,
                           issued_to, reference, notes, created_by)
VALUES (@id, @tenant_id, @branch_id, @entry_no, @type, @store_id, sqlc.narg(to_store_id), @entry_date,
        sqlc.narg(issued_to_employee_id), sqlc.narg(issued_to), sqlc.narg(reference), sqlc.narg(notes), sqlc.narg(created_by));

-- name: IvInsertMovement :exec
INSERT INTO stock_movements (id, tenant_id, entry_id, store_id, item_id, moved_on, qty, unit_cost_minor, value_minor, balance_qty)
VALUES (@id, @tenant_id, @entry_id, @store_id, @item_id, @moved_on, (@qty::float8)::numeric(12,3), @unit_cost_minor,
        @value_minor, (@balance_qty::float8)::numeric(12,3));

-- name: IvEntries :many
SELECT e.id, e.branch_id, e.entry_no, e.type, e.store_id, s.name AS store_name, e.to_store_id,
       COALESCE(t.name, '')::text AS to_store_name, e.entry_date, e.issued_to_employee_id,
       COALESCE(emp.full_name, e.issued_to, '')::text AS issued_to, COALESCE(e.reference, '')::text AS reference,
       COALESCE(e.notes, '')::text AS notes, COALESCE(u.full_name, '')::text AS created_by_name, e.created_at,
       (SELECT count(*) FROM stock_movements m WHERE m.entry_id = e.id AND m.store_id = e.store_id)::int AS lines,
       (SELECT COALESCE(sum(abs(m.value_minor)), 0) FROM stock_movements m WHERE m.entry_id = e.id AND m.store_id = e.store_id)::bigint AS value_minor
FROM stock_entries e
JOIN inventory_stores s ON s.id = e.store_id
LEFT JOIN inventory_stores t ON t.id = e.to_store_id
LEFT JOIN employees emp ON emp.id = e.issued_to_employee_id
LEFT JOIN users u ON u.id = e.created_by
WHERE e.tenant_id = @tenant_id
  AND (sqlc.narg(id)::uuid IS NULL OR e.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(store_id)::uuid IS NULL OR e.store_id = sqlc.narg(store_id)::uuid OR e.to_store_id = sqlc.narg(store_id)::uuid)
  AND (@type::text = '' OR e.type = @type)
  AND (sqlc.narg(from_date)::date IS NULL OR e.entry_date >= sqlc.narg(from_date)::date)
  AND (sqlc.narg(to_date)::date IS NULL OR e.entry_date <= sqlc.narg(to_date)::date)
  AND (@q::text = '' OR e.entry_no ILIKE '%' || @q::text || '%' OR e.reference ILIKE '%' || @q::text || '%'
       OR e.issued_to ILIKE '%' || @q::text || '%' OR emp.full_name ILIKE '%' || @q::text || '%')
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY e.entry_date DESC, e.created_at DESC
LIMIT 300;

-- name: IvEntryLines :many
SELECT m.item_id, i.name AS item_name, u.symbol AS unit_symbol, m.store_id, m.qty::float8 AS qty, m.unit_cost_minor, m.value_minor
FROM stock_movements m
JOIN inventory_items i ON i.id = m.item_id
JOIN inventory_units u ON u.id = i.unit_id
WHERE m.tenant_id = @tenant_id AND m.entry_id = @entry_id AND m.store_id = @store_id
ORDER BY m.created_at, i.name;

-- name: IvLedger :many
-- An item's movements in a store (or all stores), oldest first, with the balance after each.
SELECT m.id, m.entry_id, e.entry_no, e.type, m.store_id, s.name AS store_name, m.moved_on, m.qty::float8 AS qty,
       m.unit_cost_minor, m.value_minor, m.balance_qty::float8 AS balance_qty,
       COALESCE(emp.full_name, e.issued_to, '')::text AS issued_to, COALESCE(e.reference, '')::text AS reference, m.created_at
FROM stock_movements m
JOIN stock_entries e ON e.id = m.entry_id
JOIN inventory_stores s ON s.id = m.store_id
LEFT JOIN employees emp ON emp.id = e.issued_to_employee_id
WHERE m.tenant_id = @tenant_id AND m.item_id = @item_id
  AND (sqlc.narg(store_id)::uuid IS NULL OR m.store_id = sqlc.narg(store_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR s.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY m.created_at DESC, m.id DESC
LIMIT 500;

-- name: IvStock :many
-- Balances per store and item.
SELECT b.store_id, s.name AS store_name, b.item_id, i.name AS item_name, COALESCE(i.sku, '')::text AS sku,
       COALESCE(c.name, '')::text AS category_name, u.symbol AS unit_symbol, b.qty::float8 AS qty, b.value_minor,
       COALESCE(i.reorder_level, 0)::float8 AS reorder_level, (i.reorder_level IS NOT NULL)::bool AS has_reorder
FROM stock_balances b
JOIN inventory_stores s ON s.id = b.store_id
JOIN inventory_items i ON i.id = b.item_id
JOIN inventory_units u ON u.id = i.unit_id
LEFT JOIN inventory_categories c ON c.id = i.category_id
WHERE b.tenant_id = @tenant_id
  AND (sqlc.narg(store_id)::uuid IS NULL OR b.store_id = sqlc.narg(store_id)::uuid)
  AND (sqlc.narg(item_id)::uuid IS NULL OR b.item_id = sqlc.narg(item_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR s.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (@include_empty::bool OR b.qty > 0)
ORDER BY s.name, lower(i.name);

-- name: IvTenantZone :one
SELECT timezone FROM tenants WHERE id = @id;
