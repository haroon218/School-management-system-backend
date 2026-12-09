-- M13 Payroll setup (3.3, D049).

-- name: PayLockSetup :exec
-- Serialises first-time payroll setup per school (two first requests would both insert the defaults).
SELECT pg_advisory_xact_lock(hashtextextended('payroll_setup:' || (sqlc.arg(tenant_id)::uuid)::text, 0));

-- name: PayCountComponents :one
SELECT count(*) FROM salary_components WHERE tenant_id = @tenant_id;

-- name: PayInsertComponent :exec
INSERT INTO salary_components (id, tenant_id, name, code, kind, calc, rate_bp, is_basic, is_taxable, is_active, sort)
VALUES (@id, @tenant_id, @name, @code, @kind, @calc, @rate_bp, @is_basic, @is_taxable, @is_active, @sort);

-- name: PayUpdateComponent :exec
UPDATE salary_components SET name = @name, code = @code, kind = @kind, calc = @calc, rate_bp = @rate_bp,
    is_taxable = @is_taxable, is_active = @is_active, sort = @sort
WHERE tenant_id = @tenant_id AND id = @id;

-- name: PayListComponents :many
SELECT * FROM salary_components WHERE tenant_id = @tenant_id ORDER BY sort, kind DESC, name;

-- name: PayGetComponent :one
SELECT * FROM salary_components WHERE tenant_id = @tenant_id AND id = @id;

-- name: PayComponentInUse :one
SELECT EXISTS (SELECT 1 FROM salary_structure_lines l WHERE l.tenant_id = @tenant_id AND l.component_id = @id)::boolean AS used;

-- name: PayInsertStructure :exec
INSERT INTO salary_structures (id, tenant_id, name, description, is_active) VALUES (@id, @tenant_id, @name, @description, @is_active);

-- name: PayUpdateStructure :exec
UPDATE salary_structures SET name = @name, description = @description, is_active = @is_active
WHERE tenant_id = @tenant_id AND id = @id;

-- name: PayListStructures :many
SELECT s.*, (SELECT count(*) FROM employee_salaries es WHERE es.tenant_id = s.tenant_id AND es.salary_structure_id = s.id
             AND es.effective_to IS NULL)::int AS employees
FROM salary_structures s WHERE s.tenant_id = @tenant_id ORDER BY s.is_active DESC, s.name;

-- name: PayGetStructure :one
SELECT * FROM salary_structures WHERE tenant_id = @tenant_id AND id = @id;

-- name: PayStructureLines :many
SELECT l.component_id, l.amount_minor, l.rate_bp FROM salary_structure_lines l
WHERE l.tenant_id = @tenant_id AND l.salary_structure_id = @salary_structure_id;

-- name: PayDeleteStructureLines :exec
DELETE FROM salary_structure_lines WHERE tenant_id = @tenant_id AND salary_structure_id = @salary_structure_id;

-- name: PayInsertStructureLine :exec
INSERT INTO salary_structure_lines (id, tenant_id, salary_structure_id, component_id, amount_minor, rate_bp)
VALUES (@id, @tenant_id, @salary_structure_id, @component_id, @amount_minor, @rate_bp);

-- name: PayEmployee :one
SELECT e.id, e.branch_id, e.full_name::text AS full_name, e.employee_code, e.joining_date, e.exit_date, e.status
FROM employees e WHERE e.tenant_id = @tenant_id AND e.id = @id AND e.deleted_at IS NULL;

-- name: PaySalaryHistory :many
SELECT es.*, s.name AS structure_name, COALESCE(u.full_name, '')::text AS created_by_name
FROM employee_salaries es
JOIN salary_structures s ON s.id = es.salary_structure_id
LEFT JOIN users u ON u.id = es.created_by
WHERE es.tenant_id = @tenant_id AND es.employee_id = @employee_id
ORDER BY es.effective_from DESC;

-- name: PayLatestSalary :one
SELECT * FROM employee_salaries WHERE tenant_id = @tenant_id AND employee_id = @employee_id
ORDER BY effective_from DESC LIMIT 1 FOR UPDATE;

-- name: PayCloseSalary :exec
UPDATE employee_salaries SET effective_to = sqlc.narg(effective_to)::date WHERE tenant_id = @tenant_id AND id = @id;

-- name: PayInsertSalary :exec
INSERT INTO employee_salaries (id, tenant_id, employee_id, salary_structure_id, effective_from, amounts, lines,
    gross_minor, deductions_minor, net_minor, reason, created_by, increment_id)
VALUES (@id, @tenant_id, @employee_id, @salary_structure_id, @effective_from, @amounts, @lines,
    @gross_minor, @deductions_minor, @net_minor, @reason, @created_by, sqlc.narg(increment_id));

-- name: PayDeleteSalary :exec
DELETE FROM employee_salaries WHERE tenant_id = @tenant_id AND id = @id;

-- name: PayPreviousSalary :one
SELECT id FROM employee_salaries WHERE tenant_id = @tenant_id AND employee_id = @employee_id AND effective_from < @before::date
ORDER BY effective_from DESC LIMIT 1;

-- name: PaySalaryList :many
-- Staff with the salary in force on a date (NULLs when none), for visible branches.
SELECT e.id AS employee_id, e.full_name::text AS full_name, e.employee_code, e.branch_id, e.status,
       COALESCE(d.name, '')::text AS designation_name,
       (es.id IS NOT NULL)::boolean AS has_salary, es.effective_from, COALESCE(s.name, '')::text AS structure_name,
       COALESCE(es.gross_minor, 0)::bigint AS gross_minor, COALESCE(es.deductions_minor, 0)::bigint AS deductions_minor,
       COALESCE(es.net_minor, 0)::bigint AS net_minor
FROM employees e
LEFT JOIN designations d ON d.id = e.designation_id
LEFT JOIN LATERAL (
    SELECT x.* FROM employee_salaries x
    WHERE x.tenant_id = e.tenant_id AND x.employee_id = e.id AND x.effective_from <= @on_date::date
      AND (x.effective_to IS NULL OR x.effective_to >= @on_date::date)
    ORDER BY x.effective_from DESC LIMIT 1) es ON true
LEFT JOIN salary_structures s ON s.id = es.salary_structure_id
WHERE e.tenant_id = @tenant_id AND e.deleted_at IS NULL
  AND e.status IN ('active','on_leave')
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR e.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(q)::text IS NULL OR e.full_name ILIKE '%' || sqlc.narg(q)::text || '%' OR e.employee_code ILIKE sqlc.narg(q)::text || '%')
  AND (NOT @missing_only::boolean OR es.id IS NULL)
ORDER BY e.full_name, e.id;
