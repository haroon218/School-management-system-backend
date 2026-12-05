-- Loans, advances and income tax (3.5, D051).

-- name: PlInsertLoan :exec
INSERT INTO employee_loans (id, tenant_id, employee_id, kind, principal_minor, installment_minor, start_period, reason, created_by)
VALUES (@id, @tenant_id, @employee_id, @kind, @principal_minor, @installment_minor, @start_period, sqlc.narg(reason), @created_by);

-- name: PlLoans :many
SELECT l.id, l.employee_id, e.full_name::text AS employee_name, e.employee_code, e.branch_id, l.kind,
       l.principal_minor, l.installment_minor, l.start_period, l.reason, l.status, l.cancelled_at, l.created_at,
       COALESCE((SELECT sum(r.amount_minor) FROM loan_recoveries r WHERE r.loan_id = l.id), 0)::bigint AS recovered_minor
FROM employee_loans l JOIN employees e ON e.id = l.employee_id
WHERE l.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(employee_id)::uuid IS NULL OR l.employee_id = sqlc.narg(employee_id)::uuid)
ORDER BY l.created_at DESC;

-- name: PlLoan :one
SELECT l.id, l.employee_id, e.full_name::text AS employee_name, e.employee_code, e.branch_id, l.kind,
       l.principal_minor, l.installment_minor, l.start_period, l.reason, l.status, l.cancelled_at, l.created_at,
       COALESCE((SELECT sum(r.amount_minor) FROM loan_recoveries r WHERE r.loan_id = l.id), 0)::bigint AS recovered_minor
FROM employee_loans l JOIN employees e ON e.id = l.employee_id
WHERE l.tenant_id = @tenant_id AND l.id = @id;

-- name: PlRecoveries :many
SELECT r.period, r.amount_minor, pr.status AS run_status
FROM loan_recoveries r JOIN payslips p ON p.id = r.payslip_id JOIN payroll_runs pr ON pr.id = p.payroll_run_id
WHERE r.tenant_id = @tenant_id AND r.loan_id = @loan_id
ORDER BY r.period;

-- name: PlCancelLoan :exec
UPDATE employee_loans SET status = 'cancelled', cancelled_at = now() WHERE tenant_id = @tenant_id AND id = @id;

-- name: PlLoansDue :many
-- Active loans of a branch's staff that have started by the period and still have a balance.
SELECT l.id, l.employee_id, l.kind, l.installment_minor,
       (l.principal_minor - COALESCE((SELECT sum(r.amount_minor) FROM loan_recoveries r WHERE r.loan_id = l.id), 0))::bigint AS outstanding_minor
FROM employee_loans l JOIN employees e ON e.id = l.employee_id
WHERE l.tenant_id = @tenant_id AND e.branch_id = @branch_id AND l.status = 'active' AND l.start_period <= @period::date
ORDER BY l.created_at, l.id;

-- name: PlInsertRecovery :exec
INSERT INTO loan_recoveries (id, tenant_id, loan_id, payslip_id, period, amount_minor)
VALUES (@id, @tenant_id, @loan_id, @payslip_id, @period, @amount_minor);

-- name: PlSetting :one
SELECT value FROM settings WHERE tenant_id = @tenant_id AND key = @key AND branch_id IS NULL LIMIT 1;

-- name: PlTaxSlabs :many
SELECT * FROM tax_slabs WHERE tenant_id = @tenant_id AND fiscal_year = @fiscal_year ORDER BY from_minor;

-- name: PlDeleteTaxSlabs :exec
DELETE FROM tax_slabs WHERE tenant_id = @tenant_id AND fiscal_year = @fiscal_year;

-- name: PlInsertTaxSlab :exec
INSERT INTO tax_slabs (id, tenant_id, fiscal_year, from_minor, to_minor, fixed_minor, rate_bp)
VALUES (@id, @tenant_id, @fiscal_year, @from_minor, sqlc.narg(to_minor), @fixed_minor, @rate_bp);

-- name: PlTaxMonths :many
-- An employee's payslips from paid or locked runs in [from, to], with the tax withheld on each.
SELECT r.period, p.gross_minor, p.taxable_minor, p.net_minor,
       COALESCE((SELECT sum((l->>'amount_minor')::bigint) FROM jsonb_array_elements(p.lines) l WHERE l->>'code' = 'TAX'), 0)::bigint AS tax_minor
FROM payslips p JOIN payroll_runs r ON r.id = p.payroll_run_id
WHERE p.tenant_id = @tenant_id AND p.employee_id = @employee_id AND r.status IN ('paid','locked')
  AND r.period BETWEEN @period_from::date AND @period_to::date
ORDER BY r.period;
