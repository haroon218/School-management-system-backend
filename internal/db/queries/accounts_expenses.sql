-- 3.8 (D054): bank and cash accounts, vendors, expense bills, bill payments, other income.

-- name: AxSetMoney :exec
UPDATE accounts SET money_kind = sqlc.narg(money_kind), bank_name = sqlc.narg(bank_name),
    account_number = sqlc.narg(account_number)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AxMoneyAccounts :many
SELECT a.id, a.code, a.name, a.money_kind::text AS money_kind, a.bank_name, a.account_number, a.is_active, a.system_key,
       COALESCE((SELECT sum(l.debit_minor - l.credit_minor) FROM journal_lines l
                 JOIN journal_entries e ON e.id = l.journal_entry_id
                 WHERE l.account_id = a.id AND e.status IN ('posted','reversed')
                   AND (sqlc.narg(branch_id)::uuid IS NULL OR e.branch_id = sqlc.narg(branch_id)::uuid)), 0)::bigint AS balance_minor
FROM accounts a WHERE a.tenant_id = @tenant_id AND a.money_kind IS NOT NULL ORDER BY a.code;

-- name: AxChildCodes :many
SELECT code FROM accounts WHERE tenant_id = @tenant_id AND parent_id = @parent_id;

-- name: AxVendors :many
SELECT v.*,
       COALESCE((SELECT sum(b.total_minor - b.paid_minor) FROM expense_bills b
                 WHERE b.vendor_id = v.id AND b.status = 'approved'), 0)::bigint AS outstanding_minor
FROM vendors v WHERE v.tenant_id = @tenant_id
  AND (sqlc.narg(q)::text IS NULL OR v.name ILIKE '%' || sqlc.narg(q)::text || '%')
  AND (sqlc.narg(active)::boolean IS NULL OR v.is_active = sqlc.narg(active)::boolean)
ORDER BY lower(v.name);

-- name: AxVendor :one
SELECT * FROM vendors WHERE tenant_id = @tenant_id AND id = @id;

-- name: AxInsertVendor :exec
INSERT INTO vendors (id, tenant_id, name, contact, phone, email, tax_number, address)
VALUES (@id, @tenant_id, @name, sqlc.narg(contact), sqlc.narg(phone), sqlc.narg(email), sqlc.narg(tax_number), sqlc.narg(address));

-- name: AxUpdateVendor :exec
UPDATE vendors SET name = @name, contact = sqlc.narg(contact), phone = sqlc.narg(phone), email = sqlc.narg(email),
    tax_number = sqlc.narg(tax_number), address = sqlc.narg(address), is_active = @is_active
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AxInsertBill :exec
INSERT INTO expense_bills (id, tenant_id, branch_id, vendor_id, number, bill_date, due_date, reference, memo, total_minor,
    status, submitted_at, created_by)
VALUES (@id, @tenant_id, @branch_id, sqlc.narg(vendor_id), @number, @bill_date, sqlc.narg(due_date), sqlc.narg(reference),
    sqlc.narg(memo), @total_minor, @status, sqlc.narg(submitted_at), @created_by);

-- name: AxUpdateBill :exec
UPDATE expense_bills SET branch_id = @branch_id, vendor_id = sqlc.narg(vendor_id), bill_date = @bill_date,
    due_date = sqlc.narg(due_date), reference = sqlc.narg(reference), memo = sqlc.narg(memo), total_minor = @total_minor,
    status = @status, submitted_at = sqlc.narg(submitted_at), reject_reason = NULL, decided_by = NULL, decided_at = NULL
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AxInsertBillLine :exec
INSERT INTO expense_bill_lines (id, tenant_id, bill_id, line_no, account_id, description, amount_minor)
VALUES (@id, @tenant_id, @bill_id, @line_no, @account_id, sqlc.narg(description), @amount_minor);

-- name: AxDeleteBillLines :exec
DELETE FROM expense_bill_lines WHERE tenant_id = @tenant_id AND bill_id = @bill_id;

-- name: AxDeleteBill :exec
DELETE FROM expense_bills WHERE tenant_id = @tenant_id AND id = @id;

-- name: AxLockBill :one
SELECT * FROM expense_bills WHERE tenant_id = @tenant_id AND id = @id FOR UPDATE;

-- name: AxBill :one
SELECT b.*, br.name AS branch_name, v.name AS vendor_name, COALESCE(uc.full_name, '')::text AS created_by_name,
       COALESCE(ud.full_name, '')::text AS decided_by_name, e.number AS journal_number
FROM expense_bills b JOIN branches br ON br.id = b.branch_id LEFT JOIN vendors v ON v.id = b.vendor_id
LEFT JOIN users uc ON uc.id = b.created_by LEFT JOIN users ud ON ud.id = b.decided_by
LEFT JOIN journal_entries e ON e.id = b.journal_entry_id
WHERE b.tenant_id = @tenant_id AND b.id = @id;

-- name: AxBillLines :many
SELECT l.line_no, l.account_id, a.code AS account_code, a.name AS account_name, l.description, l.amount_minor
FROM expense_bill_lines l JOIN accounts a ON a.id = l.account_id
WHERE l.tenant_id = @tenant_id AND l.bill_id = @bill_id ORDER BY l.line_no;

-- name: AxBills :many
SELECT b.id, b.number, b.bill_date, b.due_date, b.branch_id, br.name AS branch_name, b.vendor_id, v.name AS vendor_name,
       b.reference, b.memo, b.total_minor, b.paid_minor, b.status, b.created_at
FROM expense_bills b JOIN branches br ON br.id = b.branch_id LEFT JOIN vendors v ON v.id = b.vendor_id
WHERE b.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR b.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR b.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(vendor_id)::uuid IS NULL OR b.vendor_id = sqlc.narg(vendor_id)::uuid)
  AND (sqlc.narg(status)::text IS NULL OR b.status = sqlc.narg(status)::text)
  AND (NOT @unpaid::boolean OR (b.status = 'approved' AND b.paid_minor < b.total_minor))
  AND (sqlc.narg(from_date)::date IS NULL OR b.bill_date >= sqlc.narg(from_date)::date)
  AND (sqlc.narg(to_date)::date IS NULL OR b.bill_date <= sqlc.narg(to_date)::date)
  AND (sqlc.narg(q)::text IS NULL OR b.number ILIKE '%' || sqlc.narg(q)::text || '%'
       OR b.memo ILIKE '%' || sqlc.narg(q)::text || '%' OR b.reference ILIKE '%' || sqlc.narg(q)::text || '%'
       OR v.name ILIKE '%' || sqlc.narg(q)::text || '%')
  AND (sqlc.narg(cursor_date)::date IS NULL OR (b.bill_date, b.id) < (sqlc.narg(cursor_date)::date, sqlc.narg(cursor_id)::uuid))
ORDER BY b.bill_date DESC, b.id DESC
LIMIT @lim;

-- name: AxSubmitBill :exec
UPDATE expense_bills SET status = 'pending', submitted_at = now() WHERE tenant_id = @tenant_id AND id = @id;

-- name: AxApproveBill :exec
UPDATE expense_bills SET status = 'approved', decided_by = @decided_by, decided_at = now(),
    journal_entry_id = @journal_entry_id
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AxRejectBill :exec
UPDATE expense_bills SET status = 'rejected', decided_by = @decided_by, decided_at = now(), reject_reason = @reason
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AxVoidBill :exec
UPDATE expense_bills SET status = 'void', voided_at = now() WHERE tenant_id = @tenant_id AND id = @id;

-- name: AxAddBillPaid :exec
UPDATE expense_bills SET paid_minor = paid_minor + @delta WHERE tenant_id = @tenant_id AND id = @id;

-- name: AxInsertPayment :exec
INSERT INTO expense_payments (id, tenant_id, bill_id, money_account_id, paid_on, amount_minor, reference,
    journal_entry_id, created_by)
VALUES (@id, @tenant_id, @bill_id, @money_account_id, @paid_on, @amount_minor, sqlc.narg(reference),
    @journal_entry_id, @created_by);

-- name: AxPayments :many
SELECT p.id, p.paid_on, p.amount_minor, p.reference, p.status, p.money_account_id, a.name AS money_account_name,
       e.number AS journal_number, p.created_at
FROM expense_payments p JOIN accounts a ON a.id = p.money_account_id
LEFT JOIN journal_entries e ON e.id = p.journal_entry_id
WHERE p.tenant_id = @tenant_id AND p.bill_id = @bill_id ORDER BY p.paid_on, p.created_at;

-- name: AxLockPayment :one
SELECT * FROM expense_payments WHERE tenant_id = @tenant_id AND id = @id AND bill_id = @bill_id FOR UPDATE;

-- name: AxVoidPayment :exec
UPDATE expense_payments SET status = 'void', voided_at = now() WHERE tenant_id = @tenant_id AND id = @id;

-- name: AxInsertIncome :exec
INSERT INTO income_receipts (id, tenant_id, branch_id, number, received_on, income_account_id, money_account_id,
    amount_minor, received_from, reference, memo, journal_entry_id, created_by)
VALUES (@id, @tenant_id, @branch_id, @number, @received_on, @income_account_id, @money_account_id, @amount_minor,
    sqlc.narg(received_from), sqlc.narg(reference), sqlc.narg(memo), @journal_entry_id, @created_by);

-- name: AxIncomes :many
SELECT r.id, r.number, r.received_on, r.branch_id, br.name AS branch_name, r.income_account_id, ia.code AS income_account_code,
       ia.name AS income_account_name, r.money_account_id, ma.name AS money_account_name, r.amount_minor, r.received_from,
       r.reference, r.memo, r.status, e.number AS journal_number, r.created_at
FROM income_receipts r JOIN branches br ON br.id = r.branch_id JOIN accounts ia ON ia.id = r.income_account_id
JOIN accounts ma ON ma.id = r.money_account_id LEFT JOIN journal_entries e ON e.id = r.journal_entry_id
WHERE r.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR r.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR r.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(only_id)::uuid IS NULL OR r.id = sqlc.narg(only_id)::uuid)
  AND (sqlc.narg(account_id)::uuid IS NULL OR r.income_account_id = sqlc.narg(account_id)::uuid)
  AND (sqlc.narg(from_date)::date IS NULL OR r.received_on >= sqlc.narg(from_date)::date)
  AND (sqlc.narg(to_date)::date IS NULL OR r.received_on <= sqlc.narg(to_date)::date)
  AND (sqlc.narg(q)::text IS NULL OR r.number ILIKE '%' || sqlc.narg(q)::text || '%'
       OR r.received_from ILIKE '%' || sqlc.narg(q)::text || '%' OR r.memo ILIKE '%' || sqlc.narg(q)::text || '%')
  AND (sqlc.narg(cursor_date)::date IS NULL OR (r.received_on, r.id) < (sqlc.narg(cursor_date)::date, sqlc.narg(cursor_id)::uuid))
ORDER BY r.received_on DESC, r.id DESC
LIMIT @lim;

-- name: AxLockIncome :one
SELECT * FROM income_receipts WHERE tenant_id = @tenant_id AND id = @id FOR UPDATE;

-- name: AxVoidIncome :exec
UPDATE income_receipts SET status = 'void', voided_at = now() WHERE tenant_id = @tenant_id AND id = @id;
