-- P4 (D108): bulk increments and arrears.

-- name: IncCandidates :many
-- Active staff in the filters with their latest salary revision (none = has_salary false).
SELECT e.id AS employee_id, e.full_name::text AS full_name, e.employee_code, e.branch_id,
       COALESCE(b.name, '')::text AS branch_name, COALESCE(dp.name, '')::text AS department_name,
       COALESCE(d.name, '')::text AS designation_name, e.joining_date, e.exit_date,
       (es.id IS NOT NULL)::boolean AS has_salary, es.id AS salary_id, es.salary_structure_id,
       COALESCE(s.name, '')::text AS structure_name, es.effective_from, es.amounts, es.lines,
       COALESCE(es.gross_minor, 0)::bigint AS gross_minor
FROM employees e
LEFT JOIN branches b ON b.id = e.branch_id
LEFT JOIN departments dp ON dp.id = e.department_id
LEFT JOIN designations d ON d.id = e.designation_id
LEFT JOIN LATERAL (
    SELECT x.* FROM employee_salaries x WHERE x.tenant_id = e.tenant_id AND x.employee_id = e.id
    ORDER BY x.effective_from DESC LIMIT 1) es ON true
LEFT JOIN salary_structures s ON s.id = es.salary_structure_id
WHERE e.tenant_id = @tenant_id AND e.deleted_at IS NULL AND e.status IN ('active','on_leave')
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR e.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(department_ids)::uuid[] IS NULL OR e.department_id = ANY(sqlc.narg(department_ids)::uuid[]))
  AND (sqlc.narg(designation_ids)::uuid[] IS NULL OR e.designation_id = ANY(sqlc.narg(designation_ids)::uuid[]))
  AND (sqlc.narg(structure_ids)::uuid[] IS NULL OR es.salary_structure_id = ANY(sqlc.narg(structure_ids)::uuid[]))
  AND (sqlc.narg(employment_types)::text[] IS NULL OR e.employment_type = ANY(sqlc.narg(employment_types)::text[]))
  AND (sqlc.narg(employee_ids)::uuid[] IS NULL OR e.id = ANY(sqlc.narg(employee_ids)::uuid[]))
ORDER BY e.full_name, e.id;

-- name: IncInsert :exec
INSERT INTO payroll_increments (id, tenant_id, label, effective_from, mode, target, rate_bp, amount_minor,
    round_to_minor, filters, employees, gross_before_minor, gross_after_minor, created_by)
VALUES (@id, @tenant_id, @label, @effective_from, @mode, @target, sqlc.narg(rate_bp), sqlc.narg(amount_minor),
    @round_to_minor, @filters, @employees, @gross_before_minor, @gross_after_minor, @created_by);

-- name: IncList :many
SELECT i.*, COALESCE(u.full_name, '')::text AS created_by_name,
       (SELECT count(*) FROM employee_salaries es WHERE es.increment_id = i.id)::int AS live
FROM payroll_increments i LEFT JOIN users u ON u.id = i.created_by
WHERE i.tenant_id = @tenant_id
ORDER BY i.created_at DESC
LIMIT 100;

-- name: IncLatestPeriod :one
-- The latest month with an approved, paid or locked payslip for each of these staff (for the backdating note).
SELECT COALESCE(max(r.period), '0001-01-01'::date)::date AS period
FROM payslips p JOIN payroll_runs r ON r.id = p.payroll_run_id
WHERE p.tenant_id = @tenant_id AND p.employee_id = ANY(@employee_ids::uuid[])
  AND r.status IN ('approved','paid','locked');

-- name: ArSalaries :many
-- Every revision of these staff overlapping [period_start, period_end] (any branch), for arrears.
SELECT es.employee_id, es.effective_from, es.effective_to, es.lines, es.gross_minor
FROM employee_salaries es
WHERE es.tenant_id = @tenant_id AND es.employee_id = ANY(@employee_ids::uuid[])
  AND es.effective_from <= @period_end::date AND (es.effective_to IS NULL OR es.effective_to >= @period_start::date)
ORDER BY es.employee_id, es.effective_from;

-- name: ArPaidSlips :many
-- Approved, paid and locked payslips of these staff in [from, before), any branch.
SELECT p.id, p.employee_id, r.period, p.lines
FROM payslips p JOIN payroll_runs r ON r.id = p.payroll_run_id
WHERE p.tenant_id = @tenant_id AND p.employee_id = ANY(@employee_ids::uuid[])
  AND r.status IN ('approved','paid','locked') AND r.period >= @from_period::date AND r.period < @before_period::date
ORDER BY p.employee_id, r.period;

-- name: ArSettled :many
-- Arrears already on other runs' payslips, per employee and month.
SELECT a.employee_id, a.period, sum(a.amount_minor)::bigint AS amount_minor, sum(a.taxable_minor)::bigint AS taxable_minor
FROM payroll_arrears a
WHERE a.tenant_id = @tenant_id AND a.employee_id = ANY(@employee_ids::uuid[]) AND a.payroll_run_id <> @run_id
  AND a.period >= @from_period::date
GROUP BY a.employee_id, a.period;

-- name: ArInsert :exec
INSERT INTO payroll_arrears (id, tenant_id, payroll_run_id, payslip_id, employee_id, period, amount_minor, taxable_minor)
VALUES (@id, @tenant_id, @payroll_run_id, @payslip_id, @employee_id, @period, @amount_minor, @taxable_minor);

-- name: ArByPayslip :many
SELECT period, amount_minor, taxable_minor FROM payroll_arrears
WHERE tenant_id = @tenant_id AND payslip_id = @payslip_id ORDER BY period;
