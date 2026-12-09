-- Payroll runs and payslips (3.4, D050).

-- name: PrAccount :one
SELECT * FROM employee_pay_accounts WHERE tenant_id = @tenant_id AND employee_id = @employee_id;

-- name: PrUpsertAccount :exec
INSERT INTO employee_pay_accounts (id, tenant_id, employee_id, pay_mode, bank_name, account_title, account_number)
VALUES (@id, @tenant_id, @employee_id, @pay_mode, sqlc.narg(bank_name), sqlc.narg(account_title), sqlc.narg(account_number))
ON CONFLICT (employee_id) DO UPDATE SET pay_mode = EXCLUDED.pay_mode, bank_name = EXCLUDED.bank_name,
    account_title = EXCLUDED.account_title, account_number = EXCLUDED.account_number;

-- name: PrInsertRun :exec
INSERT INTO payroll_runs (id, tenant_id, branch_id, period, note, created_by)
VALUES (@id, @tenant_id, @branch_id, @period, sqlc.narg(note), @created_by);

-- name: PrGetRun :one
SELECT r.*, b.name AS branch_name,
       COALESCE(uc.full_name, '')::text AS computed_by_name, COALESCE(ua.full_name, '')::text AS approved_by_name,
       COALESCE(up.full_name, '')::text AS paid_by_name
FROM payroll_runs r JOIN branches b ON b.id = r.branch_id
LEFT JOIN users uc ON uc.id = r.computed_by LEFT JOIN users ua ON ua.id = r.approved_by LEFT JOIN users up ON up.id = r.paid_by
WHERE r.tenant_id = @tenant_id AND r.id = @id;

-- name: PrLockRun :one
SELECT * FROM payroll_runs WHERE tenant_id = @tenant_id AND id = @id FOR UPDATE;

-- name: PrListRuns :many
SELECT r.id, r.branch_id, b.name AS branch_name, r.period, r.status, r.employees, r.gross_minor, r.deductions_minor,
       r.net_minor, r.employer_minor, jsonb_array_length(r.skipped)::int AS skipped_count, r.paid_on, r.created_at
FROM payroll_runs r JOIN branches b ON b.id = r.branch_id
WHERE r.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR r.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR r.branch_id = sqlc.narg(branch_id)::uuid)
  AND extract(year FROM r.period)::int = @year::int
ORDER BY r.period DESC, b.name;

-- name: PrSetComputed :exec
UPDATE payroll_runs SET status = 'computed', employees = @employees, gross_minor = @gross_minor,
    deductions_minor = @deductions_minor, net_minor = @net_minor, employer_minor = @employer_minor, skipped = @skipped, computed_at = now(),
    computed_by = @computed_by, approved_at = NULL, approved_by = NULL
WHERE tenant_id = @tenant_id AND id = @id;

-- name: PrSetApproved :exec
UPDATE payroll_runs SET status = 'approved', approved_at = now(), approved_by = @approved_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: PrReopen :exec
UPDATE payroll_runs SET status = 'computed', approved_at = NULL, approved_by = NULL
WHERE tenant_id = @tenant_id AND id = @id;

-- name: PrSetPaid :exec
UPDATE payroll_runs SET status = 'paid', paid_on = @paid_on, payment_ref = sqlc.narg(payment_ref), paid_by = @paid_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: PrSetLocked :exec
UPDATE payroll_runs SET status = 'locked', locked_at = now() WHERE tenant_id = @tenant_id AND id = @id;

-- name: PrDeleteRun :exec
DELETE FROM payroll_runs WHERE tenant_id = @tenant_id AND id = @id;

-- name: PrDeletePayslips :exec
DELETE FROM payslips WHERE tenant_id = @tenant_id AND payroll_run_id = @payroll_run_id;

-- name: PrRunEmployees :many
-- Branch staff employed at any point in [period_start, period_end], with their pay account and login email.
SELECT e.id, e.full_name::text AS full_name, e.employee_code, e.joining_date, e.exit_date, e.user_id,
       COALESCE(d.name, '')::text AS designation_name, COALESCE(u.email::text, '')::text AS email,
       COALESCE(a.pay_mode, 'cash')::text AS pay_mode, a.bank_name, a.account_title, a.account_number
FROM employees e
LEFT JOIN designations d ON d.id = e.designation_id
LEFT JOIN users u ON u.id = e.user_id
LEFT JOIN employee_pay_accounts a ON a.employee_id = e.id
WHERE e.tenant_id = @tenant_id AND e.branch_id = @branch_id AND e.deleted_at IS NULL
  AND e.joining_date <= @period_end::date AND (e.exit_date IS NULL OR e.exit_date >= @period_start::date)
ORDER BY e.full_name, e.id;

-- name: PrSalariesInRange :many
SELECT es.employee_id, es.effective_from, es.effective_to, es.lines, es.gross_minor
FROM employee_salaries es JOIN employees e ON e.id = es.employee_id
WHERE es.tenant_id = @tenant_id AND e.branch_id = @branch_id AND es.effective_from <= @period_end::date
  AND (es.effective_to IS NULL OR es.effective_to >= @period_start::date)
ORDER BY es.employee_id, es.effective_from;

-- name: PrUnpaidLeave :many
-- Approved leave of unpaid types overlapping the period.
SELECT lr.employee_id::uuid AS employee_id, lr.from_date, lr.to_date, lr.half_day
FROM leave_requests lr JOIN leave_types lt ON lt.id = lr.leave_type_id
WHERE lr.tenant_id = @tenant_id AND lr.branch_id = @branch_id AND lr.status = 'approved' AND NOT lt.is_paid
  AND lr.employee_id IS NOT NULL AND lr.from_date <= @period_end::date AND lr.to_date >= @period_start::date;

-- name: PrAbsences :many
-- Staff marks that affect pay: absences, half days, lates, early leaving and overtime (D050, D106).
SELECT employee_id, date, status, early_leave, overtime_minutes FROM staff_attendance
WHERE tenant_id = @tenant_id AND branch_id = @branch_id AND date BETWEEN @period_start::date AND @period_end::date
  AND (status IN ('absent','half_day','late') OR early_leave OR overtime_minutes > 0);

-- name: PrInsertPayslip :exec
INSERT INTO payslips (id, tenant_id, payroll_run_id, employee_id, employee_name, employee_code, designation_name,
    days_in_month, payable_days, unpaid_leave_days, absent_days, lines, gross_minor, deductions_minor, net_minor,
    pay_mode, bank_name, account_title, account_number, taxable_minor, employer_minor)
VALUES (@id, @tenant_id, @payroll_run_id, @employee_id, @employee_name, @employee_code, @designation_name,
    @days_in_month, (@payable_halves::int)::numeric / 2, (@unpaid_halves::int)::numeric / 2, (@absent_halves::int)::numeric / 2,
    @lines, @gross_minor, @deductions_minor, @net_minor, @pay_mode, sqlc.narg(bank_name), sqlc.narg(account_title),
    sqlc.narg(account_number), @taxable_minor, @employer_minor);

-- name: PrPayslips :many
SELECT id, payroll_run_id, employee_id, employee_name, employee_code, designation_name, days_in_month,
       (payable_days * 2)::int AS payable_halves, (unpaid_leave_days * 2)::int AS unpaid_halves,
       (absent_days * 2)::int AS absent_halves, lines, gross_minor, deductions_minor, net_minor, pay_mode, bank_name,
       account_title, account_number, notified_at, employer_minor, held, hold_reason, paid_minor, emailed_at
FROM payslips WHERE tenant_id = @tenant_id AND payroll_run_id = @payroll_run_id
ORDER BY employee_name, employee_id;

-- name: PrPayslip :one
SELECT id, payroll_run_id, employee_id, employee_name, employee_code, designation_name, days_in_month,
       (payable_days * 2)::int AS payable_halves, (unpaid_leave_days * 2)::int AS unpaid_halves,
       (absent_days * 2)::int AS absent_halves, lines, gross_minor, deductions_minor, net_minor, pay_mode, bank_name,
       account_title, account_number, notified_at, employer_minor, held, hold_reason, paid_minor, emailed_at
FROM payslips WHERE tenant_id = @tenant_id AND id = @id;

-- name: PrMyPayslips :many
-- A staff login's payslips from approved, paid or locked runs.
SELECT p.id, p.payroll_run_id, r.period, r.status AS run_status, r.paid_on, b.name AS branch_name,
       p.gross_minor, p.deductions_minor, p.net_minor
FROM payslips p JOIN payroll_runs r ON r.id = p.payroll_run_id JOIN employees e ON e.id = p.employee_id
JOIN branches b ON b.id = r.branch_id
WHERE p.tenant_id = @tenant_id AND e.user_id = @user_id AND r.status IN ('approved','paid','locked')
ORDER BY r.period DESC;

-- name: PrMyEmployee :one
SELECT id FROM employees WHERE tenant_id = @tenant_id AND user_id = @user_id AND deleted_at IS NULL;

-- name: PrMarkNotified :exec
UPDATE payslips SET notified_at = now() WHERE tenant_id = @tenant_id AND payroll_run_id = @payroll_run_id;

-- name: PrHeader :one
SELECT tn.name AS school_name, tn.currency::text AS currency, b.name AS branch_name, b.address,
       COALESCE(b.phone, '')::text AS phone
FROM branches b JOIN tenants tn ON tn.id = b.tenant_id
WHERE b.tenant_id = @tenant_id AND b.id = @branch_id;

-- P5 (D109): holds, pay mode and payments per payslip.

-- name: PpLockSlip :one
SELECT id, payroll_run_id, employee_id, employee_name, net_minor, paid_minor, held, pay_mode
FROM payslips WHERE tenant_id = @tenant_id AND id = @id FOR UPDATE;

-- name: PpSetHold :exec
UPDATE payslips SET held = @held, hold_reason = sqlc.narg(hold_reason), held_at = sqlc.narg(held_at),
    held_by = sqlc.narg(held_by)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: PpSetMode :exec
UPDATE payslips SET pay_mode = @pay_mode, bank_name = sqlc.narg(bank_name), account_title = sqlc.narg(account_title),
    account_number = sqlc.narg(account_number)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: PpAccount :one
SELECT pay_mode, bank_name, account_title, account_number FROM employee_pay_accounts
WHERE tenant_id = @tenant_id AND employee_id = @employee_id;

-- name: PpInsert :exec
INSERT INTO payslip_payments (id, tenant_id, payroll_run_id, payslip_id, amount_minor, paid_on, mode, reference, created_by)
VALUES (@id, @tenant_id, @payroll_run_id, @payslip_id, @amount_minor, @paid_on, @mode, sqlc.narg(reference), @created_by);

-- name: PpAddPaid :exec
UPDATE payslips SET paid_minor = paid_minor + @amount_minor WHERE tenant_id = @tenant_id AND id = @id;

-- name: PpBySlip :many
SELECT pp.id, pp.amount_minor, pp.paid_on, pp.mode, pp.reference, pp.created_at, COALESCE(u.full_name, '')::text AS created_by_name
FROM payslip_payments pp LEFT JOIN users u ON u.id = pp.created_by
WHERE pp.tenant_id = @tenant_id AND pp.payslip_id = @payslip_id ORDER BY pp.paid_on, pp.created_at;

-- name: PpRunHasPayments :one
SELECT EXISTS (SELECT 1 FROM payslip_payments WHERE tenant_id = @tenant_id AND payroll_run_id = @payroll_run_id)::boolean;
