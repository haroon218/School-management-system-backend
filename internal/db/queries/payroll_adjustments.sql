-- P1 (D105): one-time earnings and deductions per run, and loan/advance recovery overrides.

-- name: PaList :many
SELECT a.*, e.full_name::text AS employee_name, e.employee_code
FROM payroll_adjustments a JOIN employees e ON e.id = a.employee_id
WHERE a.tenant_id = @tenant_id AND a.payroll_run_id = @payroll_run_id
ORDER BY e.full_name, a.employee_id, a.created_at, a.id;

-- name: PaGet :one
SELECT * FROM payroll_adjustments WHERE tenant_id = @tenant_id AND payroll_run_id = @payroll_run_id AND id = @id;

-- name: PaInsert :exec
INSERT INTO payroll_adjustments (id, tenant_id, payroll_run_id, employee_id, kind, category, label, amount_minor,
                                 is_taxable, note, created_by)
VALUES (@id, @tenant_id, @payroll_run_id, @employee_id, @kind, @category, @label, @amount_minor, @is_taxable, @note,
        @created_by);

-- name: PaUpdate :exec
UPDATE payroll_adjustments SET employee_id = @employee_id, kind = @kind, category = @category, label = @label,
       amount_minor = @amount_minor, is_taxable = @is_taxable, note = @note
WHERE tenant_id = @tenant_id AND id = @id;

-- name: PaDelete :exec
DELETE FROM payroll_adjustments WHERE tenant_id = @tenant_id AND id = @id;

-- name: PaCount :one
SELECT count(*)::int FROM payroll_adjustments WHERE tenant_id = @tenant_id AND payroll_run_id = @payroll_run_id;

-- name: PaOverrides :many
SELECT * FROM payroll_recovery_overrides WHERE tenant_id = @tenant_id AND payroll_run_id = @payroll_run_id;

-- name: PaSetOverride :exec
INSERT INTO payroll_recovery_overrides (id, tenant_id, payroll_run_id, loan_id, amount_minor, note, created_by)
VALUES (@id, @tenant_id, @payroll_run_id, @loan_id, @amount_minor, @note, @created_by)
ON CONFLICT (payroll_run_id, loan_id) DO UPDATE SET amount_minor = EXCLUDED.amount_minor, note = EXCLUDED.note,
    created_by = EXCLUDED.created_by;

-- name: PaClearOverride :exec
DELETE FROM payroll_recovery_overrides WHERE tenant_id = @tenant_id AND payroll_run_id = @payroll_run_id AND loan_id = @loan_id;

-- name: PaRunLoans :many
-- A run's loans and advances that can be recovered this period, with the outstanding balance before this run.
SELECT l.id, l.employee_id, e.full_name::text AS employee_name, e.employee_code, l.kind, l.installment_minor,
       (l.principal_minor - COALESCE((SELECT sum(r.amount_minor) FROM loan_recoveries r
                                      JOIN payslips ps ON ps.id = r.payslip_id
                                      WHERE r.loan_id = l.id AND ps.payroll_run_id <> @payroll_run_id), 0))::bigint AS outstanding_minor
FROM employee_loans l JOIN employees e ON e.id = l.employee_id
WHERE l.tenant_id = @tenant_id AND e.branch_id = @branch_id AND l.status = 'active' AND l.start_period <= @period::date
ORDER BY e.full_name, l.created_at, l.id;

-- name: PaRunRecoveries :many
SELECT r.loan_id, r.amount_minor FROM loan_recoveries r JOIN payslips ps ON ps.id = r.payslip_id
WHERE r.tenant_id = @tenant_id AND ps.payroll_run_id = @payroll_run_id;

-- name: PaRunSlipLines :many
SELECT employee_id, lines FROM payslips WHERE tenant_id = @tenant_id AND payroll_run_id = @payroll_run_id;

-- name: ParGet :one
SELECT * FROM payroll_attendance_rules WHERE tenant_id = @tenant_id;

-- name: ParUpsert :exec
INSERT INTO payroll_attendance_rules (id, tenant_id, late_count, late_halves, early_count, early_halves, overtime_basis,
    overtime_component_id, overtime_hourly_minor, overtime_multiplier_bp, work_minutes, overtime_taxable, updated_by)
VALUES (@id, @tenant_id, @late_count, @late_halves, @early_count, @early_halves, @overtime_basis,
    sqlc.narg(overtime_component_id), sqlc.narg(overtime_hourly_minor), @overtime_multiplier_bp, @work_minutes,
    @overtime_taxable, @updated_by)
ON CONFLICT (tenant_id) DO UPDATE SET late_count = EXCLUDED.late_count, late_halves = EXCLUDED.late_halves,
    early_count = EXCLUDED.early_count, early_halves = EXCLUDED.early_halves, overtime_basis = EXCLUDED.overtime_basis,
    overtime_component_id = EXCLUDED.overtime_component_id, overtime_hourly_minor = EXCLUDED.overtime_hourly_minor,
    overtime_multiplier_bp = EXCLUDED.overtime_multiplier_bp, work_minutes = EXCLUDED.work_minutes,
    overtime_taxable = EXCLUDED.overtime_taxable, updated_by = EXCLUDED.updated_by;

-- name: ParComponent :one
SELECT id, name, kind, is_active FROM salary_components WHERE tenant_id = @tenant_id AND id = @id;
