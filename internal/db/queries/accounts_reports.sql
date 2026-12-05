-- 3.9 (D055): financial reports, budgets, bank reconciliation.

-- name: RpBalances :many
-- Posted totals per account in a range, optionally leaving out year-end closing entries (for P&L).
SELECT l.account_id, sum(l.debit_minor)::bigint AS debit_minor, sum(l.credit_minor)::bigint AS credit_minor
FROM journal_lines l JOIN journal_entries e ON e.id = l.journal_entry_id
WHERE l.tenant_id = @tenant_id AND e.status IN ('posted','reversed')
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR e.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(from_date)::date IS NULL OR e.date >= sqlc.narg(from_date)::date)
  AND e.date <= @to_date::date
  AND (NOT @skip_closing::boolean OR e.source_type <> 'closing')
GROUP BY l.account_id;

-- name: RpCashMoves :many
-- Net movement on bank and cash accounts per entry source in a range: inflows and outflows by source.
WITH per_entry AS (
    SELECT e.id, e.source_type, sum(l.debit_minor - l.credit_minor)::bigint AS net
    FROM journal_lines l JOIN journal_entries e ON e.id = l.journal_entry_id
    JOIN accounts a ON a.id = l.account_id
    WHERE l.tenant_id = @tenant_id AND a.money_kind IS NOT NULL AND e.status IN ('posted','reversed')
      AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
      AND (sqlc.narg(branch_id)::uuid IS NULL OR e.branch_id = sqlc.narg(branch_id)::uuid)
      AND e.date BETWEEN @from_date::date AND @to_date::date
    GROUP BY e.id, e.source_type
)
SELECT source_type,
       COALESCE(sum(net) FILTER (WHERE net > 0), 0)::bigint AS inflow_minor,
       COALESCE(-sum(net) FILTER (WHERE net < 0), 0)::bigint AS outflow_minor,
       count(*) FILTER (WHERE net <> 0)::int AS entries
FROM per_entry GROUP BY source_type ORDER BY source_type;

-- name: RpMoneyBalance :one
-- Combined bank and cash balance up to a date.
SELECT COALESCE(sum(l.debit_minor - l.credit_minor), 0)::bigint
FROM journal_lines l JOIN journal_entries e ON e.id = l.journal_entry_id JOIN accounts a ON a.id = l.account_id
WHERE l.tenant_id = @tenant_id AND a.money_kind IS NOT NULL AND e.status IN ('posted','reversed')
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR e.branch_id = sqlc.narg(branch_id)::uuid)
  AND e.date <= @to_date::date;

-- name: RpDayBook :many
-- Posted entries with their lines in a range, oldest first.
SELECT e.id AS entry_id, e.number, e.date, e.source_type, e.memo AS entry_memo, b.name AS branch_name,
       e.total_minor, e.status, l.line_no, a.code AS account_code, a.name AS account_name, l.memo,
       l.debit_minor, l.credit_minor
FROM journal_entries e JOIN journal_lines l ON l.journal_entry_id = e.id JOIN accounts a ON a.id = l.account_id
JOIN branches b ON b.id = e.branch_id
WHERE e.tenant_id = @tenant_id AND e.status IN ('posted','reversed')
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR e.branch_id = sqlc.narg(branch_id)::uuid)
  AND e.date BETWEEN @from_date::date AND @to_date::date
ORDER BY e.date, e.posted_at, e.id, l.line_no
LIMIT 5001;

-- name: BgBudgets :many
SELECT g.*, f.name AS fiscal_year_name, b.name AS branch_name,
       COALESCE((SELECT sum(amount_minor) FROM budget_lines bl WHERE bl.budget_id = g.id), 0)::bigint AS total_minor,
       (SELECT count(*) FROM budget_lines bl WHERE bl.budget_id = g.id)::int AS line_count
FROM budgets g JOIN fiscal_years f ON f.id = g.fiscal_year_id LEFT JOIN branches b ON b.id = g.branch_id
WHERE g.tenant_id = @tenant_id
  AND (sqlc.narg(fiscal_year_id)::uuid IS NULL OR g.fiscal_year_id = sqlc.narg(fiscal_year_id)::uuid)
ORDER BY f.start_date DESC, lower(g.name);

-- name: BgBudget :one
SELECT g.*, f.name AS fiscal_year_name, f.start_date, f.end_date, b.name AS branch_name
FROM budgets g JOIN fiscal_years f ON f.id = g.fiscal_year_id LEFT JOIN branches b ON b.id = g.branch_id
WHERE g.tenant_id = @tenant_id AND g.id = @id;

-- name: BgInsertBudget :exec
INSERT INTO budgets (id, tenant_id, fiscal_year_id, branch_id, name, notes, created_by)
VALUES (@id, @tenant_id, @fiscal_year_id, sqlc.narg(branch_id), @name, sqlc.narg(notes), @created_by);

-- name: BgUpdateBudget :exec
UPDATE budgets SET fiscal_year_id = @fiscal_year_id, branch_id = sqlc.narg(branch_id), name = @name,
    notes = sqlc.narg(notes)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: BgDeleteBudget :exec
DELETE FROM budgets WHERE tenant_id = @tenant_id AND id = @id;

-- name: BgDeleteLines :exec
DELETE FROM budget_lines WHERE tenant_id = @tenant_id AND budget_id = @budget_id;

-- name: BgInsertLine :exec
INSERT INTO budget_lines (id, tenant_id, budget_id, account_id, amount_minor)
VALUES (@id, @tenant_id, @budget_id, @account_id, @amount_minor);

-- name: BgLines :many
SELECT bl.account_id, a.code, a.name, a.type, bl.amount_minor
FROM budget_lines bl JOIN accounts a ON a.id = bl.account_id
WHERE bl.tenant_id = @tenant_id AND bl.budget_id = @budget_id ORDER BY a.code;

-- name: RcList :many
SELECT r.*, a.name AS account_name, a.code AS account_code,
       (SELECT count(*) FROM bank_reconciliation_items i WHERE i.reconciliation_id = r.id)::int AS cleared_count
FROM bank_reconciliations r JOIN accounts a ON a.id = r.account_id
WHERE r.tenant_id = @tenant_id AND (sqlc.narg(account_id)::uuid IS NULL OR r.account_id = sqlc.narg(account_id)::uuid)
ORDER BY r.statement_date DESC, r.created_at DESC;

-- name: RcGet :one
SELECT r.*, a.name AS account_name, a.code AS account_code
FROM bank_reconciliations r JOIN accounts a ON a.id = r.account_id
WHERE r.tenant_id = @tenant_id AND r.id = @id;

-- name: RcLock :one
SELECT * FROM bank_reconciliations WHERE tenant_id = @tenant_id AND id = @id FOR UPDATE;

-- name: RcLastCompleted :one
SELECT * FROM bank_reconciliations WHERE tenant_id = @tenant_id AND account_id = @account_id AND status = 'completed'
ORDER BY statement_date DESC, completed_at DESC LIMIT 1;

-- name: RcInsert :exec
INSERT INTO bank_reconciliations (id, tenant_id, account_id, statement_date, statement_balance_minor,
    opening_balance_minor, created_by)
VALUES (@id, @tenant_id, @account_id, @statement_date, @statement_balance_minor, @opening_balance_minor, @created_by);

-- name: RcUpdate :exec
UPDATE bank_reconciliations SET statement_date = @statement_date, statement_balance_minor = @statement_balance_minor
WHERE tenant_id = @tenant_id AND id = @id;

-- name: RcComplete :exec
UPDATE bank_reconciliations SET status = 'completed', completed_by = @completed_by, completed_at = now()
WHERE tenant_id = @tenant_id AND id = @id;

-- name: RcDelete :exec
DELETE FROM bank_reconciliations WHERE tenant_id = @tenant_id AND id = @id;

-- name: RcLines :many
-- Posted lines on the account up to the statement date that no other reconciliation cleared, with whether
-- this one cleared them.
SELECT l.id, e.id AS entry_id, e.number, e.date, e.source_type, COALESCE(l.memo, e.memo) AS memo,
       l.debit_minor, l.credit_minor, (i.reconciliation_id IS NOT NULL)::boolean AS cleared
FROM journal_lines l JOIN journal_entries e ON e.id = l.journal_entry_id
LEFT JOIN bank_reconciliation_items i ON i.journal_line_id = l.id
WHERE l.tenant_id = @tenant_id AND l.account_id = @account_id AND e.status IN ('posted','reversed')
  AND e.date <= @statement_date::date
  AND (i.reconciliation_id IS NULL OR i.reconciliation_id = @reconciliation_id)
ORDER BY e.date, e.posted_at, l.id
LIMIT 5001;

-- name: RcLineAccounts :many
-- The account and date of lines being ticked (to check they belong to the reconciliation).
SELECT l.id, l.account_id, e.date, e.status
FROM journal_lines l JOIN journal_entries e ON e.id = l.journal_entry_id
WHERE l.tenant_id = @tenant_id AND l.id = ANY(@ids::uuid[]);

-- name: RcClear :exec
INSERT INTO bank_reconciliation_items (id, tenant_id, reconciliation_id, journal_line_id)
SELECT gen_random_uuid(), @tenant_id, @reconciliation_id, unnest(@line_ids::uuid[])
ON CONFLICT DO NOTHING;

-- name: RcUnclear :exec
DELETE FROM bank_reconciliation_items
WHERE tenant_id = @tenant_id AND reconciliation_id = @reconciliation_id AND journal_line_id = ANY(@line_ids::uuid[]);

-- name: RcUnclearAfter :exec
-- Lines dated after a (moved) statement date drop out of the reconciliation.
DELETE FROM bank_reconciliation_items i USING journal_lines l, journal_entries e
WHERE i.tenant_id = @tenant_id AND i.reconciliation_id = @reconciliation_id AND l.id = i.journal_line_id
  AND e.id = l.journal_entry_id AND e.date > @statement_date::date;

-- name: RcClearedOther :many
-- Of these lines, those another reconciliation already cleared.
SELECT journal_line_id FROM bank_reconciliation_items
WHERE tenant_id = @tenant_id AND reconciliation_id <> @reconciliation_id AND journal_line_id = ANY(@line_ids::uuid[]);
