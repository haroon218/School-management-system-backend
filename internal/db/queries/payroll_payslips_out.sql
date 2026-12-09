-- P6 Payslips out (D110): email, YTD, leave balance and attendance on payslips.

-- name: PoSaveSetting :exec
INSERT INTO settings (id, tenant_id, branch_id, key, value, updated_by)
VALUES (@id, @tenant_id, NULL, @key, @value, @updated_by)
ON CONFLICT (tenant_id, branch_id, key) DO UPDATE SET value = EXCLUDED.value, updated_by = EXCLUDED.updated_by, updated_at = now();

-- name: PoRecipients :many
-- A run's payslips with the address each would be emailed to: the staff record's email, else the login's.
SELECT s.id, s.employee_id, s.employee_name, s.employee_code, s.held, s.net_minor,
       COALESCE(NULLIF(e.email::text, ''), u.email::text, '')::text AS email, e.user_id
FROM payslips s
JOIN employees e ON e.id = s.employee_id
LEFT JOIN users u ON u.id = e.user_id
WHERE s.tenant_id = @tenant_id AND s.payroll_run_id = @payroll_run_id
  AND (sqlc.narg(ids)::uuid[] IS NULL OR s.id = ANY(sqlc.narg(ids)::uuid[]))
ORDER BY s.employee_name, s.id;

-- name: PoMarkEmailed :exec
UPDATE payslips SET emailed_at = now(), email_count = email_count + 1
WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]);

-- name: PoEmailed :one
SELECT emailed_at, email_count FROM payslips WHERE tenant_id = @tenant_id AND id = @id;

-- name: PoYtd :one
-- An employee's pay from the start of the tax year to this month: approved, paid or locked payslips plus this one.
SELECT count(*)::int AS months,
       COALESCE(sum(s.gross_minor), 0)::bigint AS gross_minor,
       COALESCE(sum(s.deductions_minor), 0)::bigint AS deductions_minor,
       COALESCE(sum(s.net_minor), 0)::bigint AS net_minor,
       COALESCE(sum(s.employer_minor), 0)::bigint AS employer_minor,
       COALESCE(sum((SELECT COALESCE(sum((l->>'amount_minor')::bigint), 0) FROM jsonb_array_elements(s.lines) l
                      WHERE l->>'kind' = 'deduction' AND l->>'code' = @tax_code::text)), 0)::bigint AS tax_minor
FROM payslips s JOIN payroll_runs r ON r.id = s.payroll_run_id
WHERE s.tenant_id = @tenant_id AND s.employee_id = @employee_id
  AND r.period >= @from_period::date AND r.period <= @to_period::date
  AND (s.id = @payslip_id OR (r.status IN ('approved', 'paid', 'locked') AND r.period < @to_period::date));

-- name: PoLeave :many
-- Staff leave types with this year's balance (types with no balance row yet show their quota).
SELECT t.name, t.code, t.is_paid,
       (COALESCE(b.allocated, t.yearly_quota) * 2)::int AS allocated_halves,
       (COALESCE(b.carried, 0) * 2)::int AS carried_halves,
       (COALESCE(b.used, 0) * 2)::int AS used_halves
FROM leave_types t
LEFT JOIN leave_balances b ON b.leave_type_id = t.id AND b.employee_id = @employee_id AND b.year = @year
WHERE t.tenant_id = @tenant_id AND t.is_active AND t.applies_to IN ('staff', 'both')
ORDER BY t.sort, t.name, t.id;

-- name: PoAttendance :one
-- One employee's attendance marks in a month.
SELECT count(*)::int AS marked,
       count(*) FILTER (WHERE status = 'present')::int AS present,
       count(*) FILTER (WHERE status = 'late')::int AS late,
       count(*) FILTER (WHERE status = 'half_day')::int AS half_day,
       count(*) FILTER (WHERE status = 'absent')::int AS absent,
       count(*) FILTER (WHERE status = 'leave')::int AS on_leave,
       count(*) FILTER (WHERE early_leave)::int AS left_early,
       COALESCE(sum(overtime_minutes), 0)::int AS overtime_minutes
FROM staff_attendance
WHERE tenant_id = @tenant_id AND employee_id = @employee_id AND date >= @from_date::date AND date <= @to_date::date;
