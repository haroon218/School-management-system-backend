-- Accounting core (3.6, D052).

-- name: AcCountAccounts :one
SELECT count(*) FROM accounts WHERE tenant_id = @tenant_id;

-- name: AcInsertAccount :exec
INSERT INTO accounts (id, tenant_id, parent_id, code, name, type, is_group, system_key, description)
VALUES (@id, @tenant_id, sqlc.narg(parent_id), @code, @name, @type, @is_group, sqlc.narg(system_key), sqlc.narg(description));

-- name: AcAccounts :many
SELECT a.*, EXISTS (SELECT 1 FROM journal_lines l WHERE l.account_id = a.id) AS used
FROM accounts a WHERE a.tenant_id = @tenant_id ORDER BY a.code;

-- name: AcAccount :one
SELECT a.*, EXISTS (SELECT 1 FROM journal_lines l WHERE l.account_id = a.id) AS used
FROM accounts a WHERE a.tenant_id = @tenant_id AND a.id = @id;

-- name: AcAccountByKey :one
SELECT * FROM accounts WHERE tenant_id = @tenant_id AND system_key = @system_key;

-- name: AcUpdateAccount :exec
UPDATE accounts SET parent_id = sqlc.narg(parent_id), code = @code, name = @name, is_group = @is_group,
    is_active = @is_active, description = sqlc.narg(description)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AcDeleteAccount :exec
DELETE FROM accounts WHERE tenant_id = @tenant_id AND id = @id;

-- name: AcBalances :many
-- Posted totals per account, optionally for a branch and a date range.
SELECT l.account_id, sum(l.debit_minor)::bigint AS debit_minor, sum(l.credit_minor)::bigint AS credit_minor
FROM journal_lines l JOIN journal_entries e ON e.id = l.journal_entry_id
WHERE l.tenant_id = @tenant_id AND e.status IN ('posted','reversed')
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR e.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(from_date)::date IS NULL OR e.date >= sqlc.narg(from_date)::date)
  AND (sqlc.narg(to_date)::date IS NULL OR e.date <= sqlc.narg(to_date)::date)
GROUP BY l.account_id;

-- name: AcFiscalYears :many
SELECT * FROM fiscal_years WHERE tenant_id = @tenant_id ORDER BY start_date DESC;

-- name: AcLockFiscalYear :one
SELECT * FROM fiscal_years WHERE tenant_id = @tenant_id AND id = @id FOR UPDATE;

-- name: AcFiscalYearOn :one
-- The year a date falls in; FOR SHARE so a concurrent lock or close waits for the posting.
SELECT * FROM fiscal_years WHERE tenant_id = @tenant_id AND @on_date::date BETWEEN start_date AND end_date FOR SHARE;

-- name: AcFiscalYearOverlaps :one
SELECT EXISTS (SELECT 1 FROM fiscal_years WHERE tenant_id = @tenant_id AND start_date <= @end_date::date
    AND end_date >= @start_date::date);

-- name: AcInsertFiscalYear :exec
INSERT INTO fiscal_years (id, tenant_id, name, start_date, end_date, created_by)
VALUES (@id, @tenant_id, @name, @start_date, @end_date, @created_by);

-- name: AcSetLock :exec
UPDATE fiscal_years SET locked_through = sqlc.narg(locked_through) WHERE tenant_id = @tenant_id AND id = @id;

-- name: AcCloseYear :exec
UPDATE fiscal_years SET status = 'closed', locked_through = end_date, closed_at = now(), closed_by = @closed_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AcOpenVouchers :one
SELECT count(*) FROM journal_entries WHERE tenant_id = @tenant_id AND status IN ('draft','pending')
  AND date BETWEEN @from_date::date AND @to_date::date;

-- name: AcPostedBranches :many
SELECT DISTINCT branch_id FROM journal_entries WHERE tenant_id = @tenant_id AND status IN ('posted','reversed')
  AND date BETWEEN @from_date::date AND @to_date::date;

-- name: AcInsertEntry :exec
INSERT INTO journal_entries (id, tenant_id, branch_id, fiscal_year_id, date, source_type, source_id, memo,
    total_minor, reversal_of, created_by)
VALUES (@id, @tenant_id, @branch_id, @fiscal_year_id, @date, @source_type, sqlc.narg(source_id), sqlc.narg(memo),
    @total_minor, sqlc.narg(reversal_of), @created_by);

-- name: AcInsertLine :exec
INSERT INTO journal_lines (id, tenant_id, journal_entry_id, line_no, account_id, debit_minor, credit_minor, memo)
VALUES (@id, @tenant_id, @journal_entry_id, @line_no, @account_id, @debit_minor, @credit_minor, sqlc.narg(memo));

-- name: AcDeleteLines :exec
DELETE FROM journal_lines WHERE tenant_id = @tenant_id AND journal_entry_id = @journal_entry_id;

-- name: AcUpdateDraft :exec
UPDATE journal_entries SET branch_id = @branch_id, fiscal_year_id = @fiscal_year_id, date = @date,
    memo = sqlc.narg(memo), total_minor = @total_minor, status = 'draft', submitted_at = NULL, decided_by = NULL,
    decided_at = NULL, reject_reason = NULL
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AcLockEntry :one
SELECT * FROM journal_entries WHERE tenant_id = @tenant_id AND id = @id FOR UPDATE;

-- name: AcEntry :one
SELECT e.*, b.name AS branch_name, COALESCE(uc.full_name, '')::text AS created_by_name,
       COALESCE(ud.full_name, '')::text AS decided_by_name, ro.number AS reversal_of_number,
       rb.number AS reversed_by_number
FROM journal_entries e JOIN branches b ON b.id = e.branch_id
LEFT JOIN users uc ON uc.id = e.created_by LEFT JOIN users ud ON ud.id = e.decided_by
LEFT JOIN journal_entries ro ON ro.id = e.reversal_of LEFT JOIN journal_entries rb ON rb.id = e.reversed_by
WHERE e.tenant_id = @tenant_id AND e.id = @id;

-- name: AcLines :many
SELECT l.line_no, l.account_id, a.code AS account_code, a.name AS account_name, a.type AS account_type,
       l.debit_minor, l.credit_minor, l.memo
FROM journal_lines l JOIN accounts a ON a.id = l.account_id
WHERE l.tenant_id = @tenant_id AND l.journal_entry_id = @journal_entry_id
ORDER BY l.line_no;

-- name: AcSubmit :exec
UPDATE journal_entries SET status = 'pending', submitted_at = now() WHERE tenant_id = @tenant_id AND id = @id;

-- name: AcReject :exec
UPDATE journal_entries SET status = 'rejected', decided_by = @decided_by, decided_at = now(), reject_reason = @reject_reason
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AcPost :exec
UPDATE journal_entries SET status = 'posted', number = @number, decided_by = sqlc.narg(decided_by),
    decided_at = now(), posted_at = now()
WHERE tenant_id = @tenant_id AND id = @id;

-- name: AcMarkReversed :exec
UPDATE journal_entries SET status = 'reversed', reversed_by = @reversed_by WHERE tenant_id = @tenant_id AND id = @id;

-- name: AcDeleteEntry :exec
DELETE FROM journal_entries WHERE tenant_id = @tenant_id AND id = @id;

-- name: AcListEntries :many
SELECT e.id, e.number, e.date, e.branch_id, b.name AS branch_name, e.source_type, e.memo, e.status, e.total_minor,
       e.created_at, COALESCE(u.full_name, '')::text AS created_by_name
FROM journal_entries e JOIN branches b ON b.id = e.branch_id LEFT JOIN users u ON u.id = e.created_by
WHERE e.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR e.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(status)::text IS NULL OR e.status = sqlc.narg(status)::text)
  AND (sqlc.narg(source_type)::text IS NULL OR e.source_type = sqlc.narg(source_type)::text)
  AND (sqlc.narg(from_date)::date IS NULL OR e.date >= sqlc.narg(from_date)::date)
  AND (sqlc.narg(to_date)::date IS NULL OR e.date <= sqlc.narg(to_date)::date)
  AND (sqlc.narg(account_id)::uuid IS NULL OR EXISTS (SELECT 1 FROM journal_lines l WHERE l.journal_entry_id = e.id
       AND l.account_id = sqlc.narg(account_id)::uuid))
  AND (sqlc.narg(q)::text IS NULL OR e.number ILIKE '%' || sqlc.narg(q)::text || '%'
       OR e.memo ILIKE '%' || sqlc.narg(q)::text || '%')
  AND (sqlc.narg(cursor_date)::date IS NULL OR (e.date, e.id) < (sqlc.narg(cursor_date)::date, sqlc.narg(cursor_id)::uuid))
ORDER BY e.date DESC, e.id DESC
LIMIT @lim;

-- name: AcLedger :many
-- Posted lines on some accounts in a date range, oldest first.
SELECT e.id AS entry_id, e.number, e.date, e.source_type, e.memo AS entry_memo, b.name AS branch_name,
       l.account_id, l.memo, l.debit_minor, l.credit_minor
FROM journal_lines l JOIN journal_entries e ON e.id = l.journal_entry_id JOIN branches b ON b.id = e.branch_id
WHERE l.tenant_id = @tenant_id AND l.account_id = ANY(@account_ids::uuid[]) AND e.status IN ('posted','reversed')
  AND e.date BETWEEN @from_date::date AND @to_date::date
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR e.branch_id = sqlc.narg(branch_id)::uuid)
ORDER BY e.date, e.posted_at, e.id, l.line_no
LIMIT 5001;

-- name: AcTenantZone :one
SELECT timezone FROM tenants WHERE id = @id;

-- name: AcSetting :one
SELECT value FROM settings WHERE tenant_id = @tenant_id AND key = @key AND branch_id IS NULL LIMIT 1;

-- name: AcLatestPostedBySource :one
SELECT * FROM journal_entries
WHERE tenant_id = @tenant_id AND source_type = @source_type AND source_id = @source_id AND status = 'posted'
ORDER BY created_at DESC, id DESC LIMIT 1 FOR UPDATE;

-- name: AcAccountByCode :one
SELECT * FROM accounts WHERE tenant_id = @tenant_id AND lower(code) = lower(@code);
