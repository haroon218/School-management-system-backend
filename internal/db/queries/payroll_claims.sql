-- P7 (D111): staff reimbursement claims.

-- name: ClInsert :exec
INSERT INTO reimbursement_claims (id, tenant_id, employee_id, category, title, expense_date, amount_minor, note, created_by)
VALUES (@id, @tenant_id, @employee_id, @category, @title, @expense_date, @amount_minor, sqlc.narg(note), @created_by);

-- name: ClAddReceipt :exec
INSERT INTO claim_receipts (tenant_id, claim_id, file_id) VALUES (@tenant_id, @claim_id, @file_id);

-- name: ClList :many
-- state: submitted | approved (not yet in a run) | in_payroll | paid | rejected | cancelled.
SELECT c.id, c.employee_id, e.full_name::text AS employee_name, e.employee_code, e.branch_id, c.category, c.title,
       c.expense_date, c.amount_minor, c.note, c.status, c.approved_minor, c.pay_via, c.decided_at, c.decision_note,
       c.payroll_run_id, c.payslip_id, c.paid_on, c.paid_mode, c.payment_ref, c.created_at,
       pr.period AS run_period, COALESCE(ps.paid_minor >= ps.net_minor, false)::boolean AS slip_paid,
       ps.paid_on::date AS slip_paid_on,
       (SELECT count(*) FROM claim_receipts r WHERE r.claim_id = c.id)::int AS receipts
FROM reimbursement_claims c
JOIN employees e ON e.id = c.employee_id
LEFT JOIN payroll_runs pr ON pr.id = c.payroll_run_id
LEFT JOIN LATERAL (SELECT s.paid_minor, s.net_minor, (SELECT max(pp.paid_on) FROM payslip_payments pp WHERE pp.payslip_id = s.id)::date AS paid_on
                   FROM payslips s WHERE s.id = c.payslip_id) ps ON true
WHERE c.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(employee_id)::uuid IS NULL OR c.employee_id = sqlc.narg(employee_id)::uuid)
  AND (sqlc.narg(id)::uuid IS NULL OR c.id = sqlc.narg(id)::uuid)
ORDER BY c.created_at DESC
LIMIT 500;

-- name: ClLock :one
SELECT c.id, c.employee_id, e.full_name::text AS employee_name, e.branch_id, e.user_id,
       COALESCE(u.email::text, '')::text AS email, c.title, c.category, c.amount_minor, c.approved_minor, c.status,
       c.pay_via, c.payroll_run_id, c.payslip_id, c.created_by
FROM reimbursement_claims c JOIN employees e ON e.id = c.employee_id LEFT JOIN users u ON u.id = e.user_id
WHERE c.tenant_id = @tenant_id AND c.id = @id
FOR UPDATE OF c;

-- name: ClReceipts :many
SELECT r.file_id, f.file_name, f.mime, f.size_bytes
FROM claim_receipts r JOIN files f ON f.id = r.file_id
WHERE r.tenant_id = @tenant_id AND r.claim_id = @claim_id
ORDER BY r.created_at, r.file_id;

-- name: ClDecide :exec
UPDATE reimbursement_claims
SET status = @status, approved_minor = sqlc.narg(approved_minor), pay_via = sqlc.narg(pay_via),
    decided_by = @decided_by, decided_at = now(), decision_note = sqlc.narg(decision_note)
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ClCancel :exec
UPDATE reimbursement_claims SET status = 'cancelled' WHERE tenant_id = @tenant_id AND id = @id;

-- name: ClSetPaid :exec
UPDATE reimbursement_claims
SET status = 'paid', pay_via = 'accounts', paid_on = @paid_on, paid_mode = @paid_mode, payment_ref = sqlc.narg(payment_ref), paid_by = @paid_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ClRelease :exec
-- A run being recomputed lets go of the claims it carried.
UPDATE reimbursement_claims SET payroll_run_id = NULL, payslip_id = NULL
WHERE tenant_id = @tenant_id AND payroll_run_id = @payroll_run_id;

-- name: ClDue :many
-- Approved payroll claims of a branch's staff that no run carries yet, oldest first.
SELECT c.id, c.employee_id, c.title, c.approved_minor::bigint AS approved_minor
FROM reimbursement_claims c JOIN employees e ON e.id = c.employee_id
WHERE c.tenant_id = @tenant_id AND e.branch_id = @branch_id AND c.status = 'approved' AND c.pay_via = 'payroll'
  AND c.payroll_run_id IS NULL
ORDER BY c.decided_at, c.id;

-- name: ClLink :exec
UPDATE reimbursement_claims SET payroll_run_id = @payroll_run_id, payslip_id = @payslip_id
WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]);
