-- School store sales (M19, 4.13, D074).

-- name: SsStudent :one
SELECT id, full_name, admission_no, branch_id, status FROM students
WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: SsInsert :exec
INSERT INTO store_sales (id, tenant_id, branch_id, sale_no, store_id, student_id, buyer_name, sale_date, payment, total_minor,
                         entry_id, invoice_id, notes, created_by)
VALUES (@id, @tenant_id, @branch_id, @sale_no, @store_id, sqlc.narg(student_id), sqlc.narg(buyer_name), @sale_date, @payment,
        @total_minor, @entry_id, sqlc.narg(invoice_id), sqlc.narg(notes), sqlc.narg(created_by));

-- name: SsInsertLine :exec
INSERT INTO store_sale_lines (id, tenant_id, sale_id, line_no, item_id, qty, unit_price_minor, amount_minor)
VALUES (@id, @tenant_id, @sale_id, @line_no, @item_id, (@qty::float8)::numeric(12,3), @unit_price_minor, @amount_minor);

-- name: SsList :many
SELECT s.id, s.branch_id, s.sale_no, s.store_id, st.name AS store_name, s.student_id,
       COALESCE(stu.full_name, s.buyer_name, '')::text AS buyer_name, COALESCE(stu.admission_no, '')::text AS admission_no,
       s.sale_date, s.payment, s.total_minor, s.entry_id, e.entry_no, s.invoice_id,
       COALESCE(inv.number, '')::text AS invoice_no, COALESCE(s.notes, '')::text AS notes,
       COALESCE(u.full_name, '')::text AS created_by_name, s.created_at,
       (SELECT count(*) FROM store_sale_lines l WHERE l.sale_id = s.id)::int AS lines
FROM store_sales s
JOIN inventory_stores st ON st.id = s.store_id
JOIN stock_entries e ON e.id = s.entry_id
LEFT JOIN students stu ON stu.id = s.student_id
LEFT JOIN invoices inv ON inv.id = s.invoice_id
LEFT JOIN users u ON u.id = s.created_by
WHERE s.tenant_id = @tenant_id
  AND (sqlc.narg(id)::uuid IS NULL OR s.id = sqlc.narg(id)::uuid)
  AND (sqlc.narg(student_id)::uuid IS NULL OR s.student_id = sqlc.narg(student_id)::uuid)
  AND (sqlc.narg(store_id)::uuid IS NULL OR s.store_id = sqlc.narg(store_id)::uuid)
  AND (@payment::text = '' OR s.payment = @payment)
  AND (sqlc.narg(from_date)::date IS NULL OR s.sale_date >= sqlc.narg(from_date)::date)
  AND (sqlc.narg(to_date)::date IS NULL OR s.sale_date <= sqlc.narg(to_date)::date)
  AND (@q::text = '' OR s.sale_no ILIKE '%' || @q::text || '%' OR stu.full_name ILIKE '%' || @q::text || '%'
       OR stu.admission_no ILIKE '%' || @q::text || '%' OR s.buyer_name ILIKE '%' || @q::text || '%')
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR s.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY s.sale_date DESC, s.created_at DESC
LIMIT 300;

-- name: SsLines :many
SELECT l.line_no, l.item_id, i.name AS item_name, u.symbol AS unit_symbol, l.qty::float8 AS qty, l.unit_price_minor,
       l.amount_minor
FROM store_sale_lines l
JOIN inventory_items i ON i.id = l.item_id
JOIN inventory_units u ON u.id = i.unit_id
WHERE l.tenant_id = @tenant_id AND l.sale_id = @sale_id
ORDER BY l.line_no;

-- name: SsMyPurchases :many
-- A guardian's children's store purchases, newest first.
SELECT s.id, s.sale_no, s.student_id, stu.full_name AS student_name, s.sale_date, s.payment, s.total_minor,
       COALESCE(inv.number, '')::text AS invoice_no
FROM store_sales s
JOIN students stu ON stu.id = s.student_id
JOIN student_guardians sg ON sg.student_id = s.student_id
JOIN guardians g ON g.id = sg.guardian_id
LEFT JOIN invoices inv ON inv.id = s.invoice_id
WHERE s.tenant_id = @tenant_id AND g.user_id = @user_id
ORDER BY s.sale_date DESC, s.created_at DESC
LIMIT 100;
