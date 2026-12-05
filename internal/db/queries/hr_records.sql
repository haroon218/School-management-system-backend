-- M06 staff records (3.2, D048): contracts, documents, exits.

-- name: HrListContracts :many
SELECT c.id, c.type, c.start_date, c.end_date, c.salary_minor, c.terms, c.file_id,
       COALESCE(f.file_name, '')::text AS file_name, c.created_at
FROM employee_contracts c
LEFT JOIN files f ON f.tenant_id = c.tenant_id AND f.id = c.file_id
WHERE c.tenant_id = @tenant_id AND c.employee_id = @employee_id
ORDER BY c.start_date DESC, c.id DESC;

-- name: HrGetContract :one
SELECT * FROM employee_contracts WHERE tenant_id = @tenant_id AND employee_id = @employee_id AND id = @id FOR UPDATE;

-- name: HrContractOverlaps :one
-- Another contract of the employee whose dates meet [from, to] (to NULL = open-ended).
SELECT EXISTS (SELECT 1 FROM employee_contracts c
  WHERE c.tenant_id = @tenant_id AND c.employee_id = @employee_id AND c.id <> @except_id
    AND c.start_date <= COALESCE(sqlc.narg(to_date)::date, 'infinity'::date)
    AND COALESCE(c.end_date, 'infinity'::date) >= @from_date::date)::boolean AS overlaps;

-- name: HrOpenContractBefore :one
-- The open-ended contract that starts before a date (closed when a newer contract is added).
SELECT id, start_date FROM employee_contracts
WHERE tenant_id = @tenant_id AND employee_id = @employee_id AND end_date IS NULL AND start_date < @before::date
FOR UPDATE;

-- name: HrInsertContract :exec
INSERT INTO employee_contracts (id, tenant_id, employee_id, type, start_date, end_date, salary_minor, terms, file_id, created_by)
VALUES (@id, @tenant_id, @employee_id, @type, @start_date, @end_date, @salary_minor, @terms, @file_id, @created_by);

-- name: HrUpdateContract :exec
UPDATE employee_contracts SET type = @type, start_date = @start_date, end_date = @end_date, salary_minor = @salary_minor,
    terms = @terms, file_id = @file_id
WHERE tenant_id = @tenant_id AND id = @id;

-- name: HrEndContract :exec
UPDATE employee_contracts SET end_date = @end_date WHERE tenant_id = @tenant_id AND id = @id;

-- name: HrEndOpenContracts :exec
-- On exit: contracts still running after the last working day end on it.
UPDATE employee_contracts SET end_date = @end_date::date
WHERE tenant_id = @tenant_id AND employee_id = @employee_id AND start_date <= @end_date::date
  AND (end_date IS NULL OR end_date > @end_date::date);

-- name: HrDeleteContract :exec
DELETE FROM employee_contracts WHERE tenant_id = @tenant_id AND id = @id;

-- name: HrCurrentContractType :one
-- The type of the contract running on a date, if any.
SELECT type FROM employee_contracts
WHERE tenant_id = @tenant_id AND employee_id = @employee_id AND start_date <= @on_date::date
  AND (end_date IS NULL OR end_date >= @on_date::date)
ORDER BY start_date DESC LIMIT 1;

-- name: HrSetEmploymentType :exec
UPDATE employees SET employment_type = @employment_type, updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- name: HrDocumentFileOK :one
-- A ready employee_document file that no document or contract uses yet (except the given contract).
SELECT (EXISTS (SELECT 1 FROM files f WHERE f.tenant_id = @tenant_id::uuid AND f.id = @file_id::uuid
                 AND f.owner_type = 'employee_document' AND f.status = 'ready' AND f.deleted_at IS NULL)
    AND NOT EXISTS (SELECT 1 FROM employee_documents d WHERE d.tenant_id = @tenant_id::uuid AND d.file_id = @file_id::uuid)
    AND NOT EXISTS (SELECT 1 FROM employee_contracts c WHERE c.tenant_id = @tenant_id::uuid AND c.file_id = @file_id::uuid
                    AND c.id <> @except_contract::uuid))::boolean AS ok;

-- name: HrListDocuments :many
SELECT d.id, d.type, d.file_id, f.file_name, f.mime, f.size_bytes, d.verified_by, d.verified_at,
       COALESCE(vu.full_name, '')::text AS verified_by_name, d.created_at
FROM employee_documents d
JOIN files f ON f.tenant_id = d.tenant_id AND f.id = d.file_id
LEFT JOIN users vu ON vu.id = d.verified_by
WHERE d.tenant_id = @tenant_id AND d.employee_id = @employee_id
ORDER BY d.created_at, d.id;

-- name: HrInsertDocument :exec
INSERT INTO employee_documents (id, tenant_id, employee_id, type, file_id, created_by)
VALUES (@id, @tenant_id, @employee_id, @type, @file_id, @created_by);

-- name: HrGetDocument :one
SELECT * FROM employee_documents WHERE tenant_id = @tenant_id AND employee_id = @employee_id AND id = @id;

-- name: HrVerifyDocument :exec
UPDATE employee_documents SET verified_by = @verified_by, verified_at = @verified_at
WHERE tenant_id = @tenant_id AND id = @id AND verified_at IS NULL;

-- name: HrDeleteDocument :exec
DELETE FROM employee_documents WHERE tenant_id = @tenant_id AND id = @id;

-- name: HrGetExit :one
SELECT x.*, COALESCE(su.full_name, '')::text AS settled_by_name, COALESCE(ru.full_name, '')::text AS recorded_by_name
FROM employee_exits x
LEFT JOIN users su ON su.id = x.settled_by
LEFT JOIN users ru ON ru.id = x.recorded_by
WHERE x.tenant_id = @tenant_id AND x.employee_id = @employee_id;

-- name: HrInsertExit :exec
INSERT INTO employee_exits (id, tenant_id, employee_id, kind, notice_date, last_working_day, reason, previous_status, recorded_by)
VALUES (@id, @tenant_id, @employee_id, @kind, @notice_date, @last_working_day, @reason, @previous_status, @recorded_by);

-- name: HrSettleExit :exec
UPDATE employee_exits SET settlement_status = @settlement_status, settlement_note = @settlement_note,
    settled_by = @settled_by, settled_at = @settled_at
WHERE tenant_id = @tenant_id AND employee_id = @employee_id;

-- name: HrDeleteExit :exec
DELETE FROM employee_exits WHERE tenant_id = @tenant_id AND employee_id = @employee_id;

-- name: HrLeaveAfter :many
-- Pending or approved leave that starts after a date (cancelled when someone leaves).
SELECT id FROM leave_requests
WHERE tenant_id = @tenant_id AND employee_id = @employee_id AND status IN ('pending','approved') AND from_date > @after::date
ORDER BY from_date;
