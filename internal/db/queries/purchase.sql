-- Purchase orders and goods receipts (M19, 4.12b, D073).

-- name: PoVendors :many
SELECT id, name, COALESCE(phone, '')::text AS phone FROM vendors
WHERE tenant_id = @tenant_id AND is_active AND (@q::text = '' OR name ILIKE '%' || @q::text || '%')
ORDER BY name
LIMIT 50;

-- name: PoVendor :one
SELECT id, name, is_active FROM vendors WHERE tenant_id = @tenant_id AND id = @id;

-- name: PoInsert :exec
INSERT INTO purchase_orders (id, tenant_id, branch_id, po_no, vendor_id, store_id, order_date, expected_date, status, notes,
                             created_by, ordered_at)
VALUES (@id, @tenant_id, @branch_id, @po_no, @vendor_id, @store_id, @order_date, sqlc.narg(expected_date), @status,
        sqlc.narg(notes), sqlc.narg(created_by), sqlc.narg(ordered_at));

-- name: PoUpdate :exec
UPDATE purchase_orders SET vendor_id = @vendor_id, store_id = @store_id, branch_id = @branch_id, order_date = @order_date,
    expected_date = sqlc.narg(expected_date), notes = sqlc.narg(notes)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: PoSetStatus :exec
UPDATE purchase_orders SET status = @status,
    ordered_at = CASE WHEN @status = 'ordered' AND ordered_at IS NULL THEN now() ELSE ordered_at END,
    closed_at = CASE WHEN @status IN ('received','closed','cancelled') THEN now() ELSE NULL END
WHERE tenant_id = @tenant_id AND id = @id;

-- name: PoDelete :exec
DELETE FROM purchase_orders WHERE tenant_id = @tenant_id AND id = @id;

-- name: PoLock :one
SELECT id, branch_id, po_no, vendor_id, store_id, status FROM purchase_orders
WHERE tenant_id = @tenant_id AND id = @id
FOR UPDATE;

-- name: PoDeleteLines :exec
DELETE FROM purchase_order_lines WHERE tenant_id = @tenant_id AND po_id = @po_id;

-- name: PoInsertLine :exec
INSERT INTO purchase_order_lines (id, tenant_id, po_id, line_no, item_id, qty, unit_cost_minor)
VALUES (@id, @tenant_id, @po_id, @line_no, @item_id, (@qty::float8)::numeric(12,3), @unit_cost_minor);

-- name: PoAddReceived :exec
UPDATE purchase_order_lines SET received_qty = received_qty + (@qty::float8)::numeric(12,3)
WHERE tenant_id = @tenant_id AND po_id = @po_id AND item_id = @item_id;

-- name: PoList :many
SELECT o.id, o.branch_id, o.po_no, o.vendor_id, v.name AS vendor_name, o.store_id, s.name AS store_name, o.order_date,
       o.expected_date, o.status, COALESCE(o.notes, '')::text AS notes, COALESCE(u.full_name, '')::text AS created_by_name,
       o.ordered_at, o.closed_at, o.created_at,
       (SELECT count(*) FROM purchase_order_lines l WHERE l.po_id = o.id)::int AS lines,
       (SELECT COALESCE(sum(round(l.qty * l.unit_cost_minor)), 0) FROM purchase_order_lines l WHERE l.po_id = o.id)::bigint AS total_minor,
       (SELECT COALESCE(sum(round(l.received_qty * l.unit_cost_minor)), 0) FROM purchase_order_lines l WHERE l.po_id = o.id)::bigint AS received_minor
FROM purchase_orders o
JOIN vendors v ON v.id = o.vendor_id
JOIN inventory_stores s ON s.id = o.store_id
LEFT JOIN users u ON u.id = o.created_by
WHERE o.tenant_id = @tenant_id
  AND (sqlc.narg(id)::uuid IS NULL OR o.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(vendor_id)::uuid IS NULL OR o.vendor_id = sqlc.narg(vendor_id)::uuid)
  AND (sqlc.narg(store_id)::uuid IS NULL OR o.store_id = sqlc.narg(store_id)::uuid)
  AND (@status::text = '' OR o.status = @status OR (@status = 'open' AND o.status IN ('ordered','partial')))
  AND (@q::text = '' OR o.po_no ILIKE '%' || @q::text || '%' OR v.name ILIKE '%' || @q::text || '%')
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR o.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY o.order_date DESC, o.created_at DESC
LIMIT 300;

-- name: PoLines :many
SELECT l.line_no, l.item_id, i.name AS item_name, u.symbol AS unit_symbol, i.active AS item_active, u.decimals,
       l.qty::float8 AS qty, l.unit_cost_minor, l.received_qty::float8 AS received_qty
FROM purchase_order_lines l
JOIN inventory_items i ON i.id = l.item_id
JOIN inventory_units u ON u.id = i.unit_id
WHERE l.tenant_id = @tenant_id AND l.po_id = @po_id
ORDER BY l.line_no;

-- name: PoReceipts :many
SELECT e.id, e.entry_no, e.entry_date, COALESCE(e.reference, '')::text AS reference, e.bill_id,
       COALESCE(b.number, '')::text AS bill_number, COALESCE(b.status, '')::text AS bill_status,
       COALESCE(u.full_name, '')::text AS created_by_name, e.created_at,
       (SELECT COALESCE(sum(m.value_minor), 0) FROM stock_movements m WHERE m.entry_id = e.id)::bigint AS value_minor
FROM stock_entries e
LEFT JOIN expense_bills b ON b.id = e.bill_id
LEFT JOIN users u ON u.id = e.created_by
WHERE e.tenant_id = @tenant_id AND e.purchase_order_id = @po_id
ORDER BY e.created_at;

-- name: PoLinkEntry :exec
UPDATE stock_entries SET purchase_order_id = @purchase_order_id, bill_id = sqlc.narg(bill_id)
WHERE tenant_id = @tenant_id AND id = @id;
