-- P3 Statutory and voluntary schemes (D107).

-- name: PsList :many
SELECT s.*,
       (SELECT count(*) FROM payroll_scheme_members m WHERE m.scheme_id = s.id)::int AS member_count,
       EXISTS (SELECT 1 FROM payslip_contributions c WHERE c.scheme_id = s.id)::bool AS used
FROM payroll_schemes s WHERE s.tenant_id = @tenant_id
ORDER BY s.is_active DESC, s.name, s.id;

-- name: PsGet :one
SELECT s.*,
       (SELECT count(*) FROM payroll_scheme_members m WHERE m.scheme_id = s.id)::int AS member_count,
       EXISTS (SELECT 1 FROM payslip_contributions c WHERE c.scheme_id = s.id)::bool AS used
FROM payroll_schemes s WHERE s.tenant_id = @tenant_id AND s.id = @id;

-- name: PsCodeTaken :one
SELECT EXISTS (SELECT 1 FROM payroll_schemes WHERE tenant_id = @tenant_id AND code = @code AND id <> @id)::bool;

-- name: PsCount :one
SELECT count(*) FROM payroll_schemes WHERE tenant_id = @tenant_id;

-- name: PsInsert :exec
INSERT INTO payroll_schemes (id, tenant_id, name, code, category, base, employee_calc, employee_rate_bp,
    employee_fixed_minor, employer_calc, employer_rate_bp, employer_fixed_minor, base_ceiling_minor,
    employee_cap_minor, employer_cap_minor, employee_tax_deductible, membership, is_active)
VALUES (@id, @tenant_id, @name, @code, @category, @base, @employee_calc, sqlc.narg(employee_rate_bp),
    sqlc.narg(employee_fixed_minor), @employer_calc, sqlc.narg(employer_rate_bp), sqlc.narg(employer_fixed_minor),
    sqlc.narg(base_ceiling_minor), sqlc.narg(employee_cap_minor), sqlc.narg(employer_cap_minor),
    @employee_tax_deductible, @membership, @is_active);

-- name: PsUpdate :exec
UPDATE payroll_schemes SET name = @name, code = @code, category = @category, base = @base,
    employee_calc = @employee_calc, employee_rate_bp = sqlc.narg(employee_rate_bp),
    employee_fixed_minor = sqlc.narg(employee_fixed_minor), employer_calc = @employer_calc,
    employer_rate_bp = sqlc.narg(employer_rate_bp), employer_fixed_minor = sqlc.narg(employer_fixed_minor),
    base_ceiling_minor = sqlc.narg(base_ceiling_minor), employee_cap_minor = sqlc.narg(employee_cap_minor),
    employer_cap_minor = sqlc.narg(employer_cap_minor), employee_tax_deductible = @employee_tax_deductible,
    membership = @membership, is_active = @is_active
WHERE tenant_id = @tenant_id AND id = @id;

-- name: PsDelete :exec
DELETE FROM payroll_schemes WHERE tenant_id = @tenant_id AND id = @id;

-- name: PsActive :many
SELECT * FROM payroll_schemes WHERE tenant_id = @tenant_id AND is_active ORDER BY name, id;

-- name: PsMembers :many
SELECT m.employee_id, m.member_number, e.full_name::text AS employee_name, e.employee_code,
       COALESCE(b.name, '')::text AS branch_name
FROM payroll_scheme_members m JOIN employees e ON e.id = m.employee_id LEFT JOIN branches b ON b.id = e.branch_id
WHERE m.tenant_id = @tenant_id AND m.scheme_id = @scheme_id
ORDER BY e.full_name, e.id;

-- name: PsEnrolled :many
-- Members of the active "enrolled" schemes, for computing a run.
SELECT m.scheme_id, m.employee_id FROM payroll_scheme_members m
JOIN payroll_schemes s ON s.id = m.scheme_id
WHERE m.tenant_id = @tenant_id AND s.is_active AND s.membership = 'enrolled';

-- name: PsClearMembers :exec
DELETE FROM payroll_scheme_members WHERE tenant_id = @tenant_id AND scheme_id = @scheme_id;

-- name: PsInsertMembers :exec
INSERT INTO payroll_scheme_members (id, tenant_id, scheme_id, employee_id, member_number)
SELECT u.id, @tenant_id::uuid, @scheme_id::uuid, u.employee_id, NULLIF(u.member_number, '')
FROM (SELECT unnest(@ids::uuid[]) AS id, unnest(@employee_ids::uuid[]) AS employee_id,
             unnest(@member_numbers::text[]) AS member_number) u;

-- name: PsEmployeesExist :one
SELECT count(*)::int FROM employees WHERE tenant_id = @tenant_id AND deleted_at IS NULL AND id = ANY(@ids::uuid[]);

-- name: PcInsert :exec
INSERT INTO payslip_contributions (id, tenant_id, payslip_id, payroll_run_id, scheme_id, employee_id, base_minor,
    employee_minor, employer_minor)
VALUES (@id, @tenant_id, @payslip_id, @payroll_run_id, @scheme_id, @employee_id, @base_minor, @employee_minor,
    @employer_minor);

-- name: PcByPayslip :many
SELECT c.scheme_id, s.code, s.name, s.category, c.base_minor, c.employee_minor, c.employer_minor
FROM payslip_contributions c JOIN payroll_schemes s ON s.id = c.scheme_id
WHERE c.tenant_id = @tenant_id AND c.payslip_id = @payslip_id
ORDER BY s.name, s.id;

-- name: PcByRun :many
-- A run's contributions by scheme category, for the accrual journal.
SELECT s.category, sum(c.employee_minor)::bigint AS employee_minor, sum(c.employer_minor)::bigint AS employer_minor
FROM payslip_contributions c JOIN payroll_schemes s ON s.id = c.scheme_id
WHERE c.tenant_id = @tenant_id AND c.payroll_run_id = @payroll_run_id
GROUP BY s.category;

-- name: PcReport :many
-- A scheme's contributions from approved, paid and locked runs between two months, at the caller's branches.
SELECT to_char(r.period, 'YYYY-MM')::text AS period, r.branch_id, b.name AS branch_name, c.employee_id,
       p.employee_name, p.employee_code, m.member_number, c.base_minor, c.employee_minor, c.employer_minor
FROM payslip_contributions c
JOIN payroll_runs r ON r.id = c.payroll_run_id
JOIN payslips p ON p.id = c.payslip_id
JOIN branches b ON b.id = r.branch_id
LEFT JOIN payroll_scheme_members m ON m.scheme_id = c.scheme_id AND m.employee_id = c.employee_id
WHERE c.tenant_id = @tenant_id AND c.scheme_id = @scheme_id AND r.status IN ('approved','paid','locked')
  AND r.period BETWEEN @from_period::date AND @to_period::date
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR r.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY r.period, p.employee_name, c.employee_id;
