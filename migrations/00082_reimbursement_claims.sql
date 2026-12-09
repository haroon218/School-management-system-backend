-- +goose Up
-- P7 (D111): staff reimbursement claims. Staff claim what they spent for the school with receipts; a claim is
-- approved (whole or in part) or rejected, then paid on the next payroll run (a non-taxable payslip line) or straight
-- from Accounts. Receipts are files of owner type claim_receipt.
CREATE TABLE reimbursement_claims (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants (id),
    employee_id    uuid NOT NULL REFERENCES employees (id),
    category       text NOT NULL CHECK (category IN ('travel', 'meals', 'supplies', 'training', 'medical', 'phone', 'other')),
    title          text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 120),
    expense_date   date NOT NULL,
    amount_minor   bigint NOT NULL CHECK (amount_minor > 0),
    note           text CHECK (char_length(note) <= 500),
    status         text NOT NULL DEFAULT 'submitted' CHECK (status IN ('submitted', 'approved', 'rejected', 'paid', 'cancelled')),
    approved_minor bigint CHECK (approved_minor > 0 AND approved_minor <= amount_minor),
    pay_via        text CHECK (pay_via IN ('payroll', 'accounts')),
    decided_by     uuid REFERENCES users (id),
    decided_at     timestamptz,
    decision_note  text CHECK (char_length(decision_note) <= 500),
    payroll_run_id uuid REFERENCES payroll_runs (id) ON DELETE SET NULL,
    payslip_id     uuid REFERENCES payslips (id) ON DELETE SET NULL,
    paid_on        date,
    paid_mode      text CHECK (paid_mode IN ('bank', 'cash')),
    payment_ref    text CHECK (char_length(payment_ref) <= 120),
    paid_by        uuid REFERENCES users (id),
    created_by     uuid REFERENCES users (id),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CHECK (status <> 'approved' OR (approved_minor IS NOT NULL AND pay_via IS NOT NULL))
);
CREATE INDEX ix_reimbursement_claims__employee ON reimbursement_claims (tenant_id, employee_id, created_at DESC);
CREATE INDEX ix_reimbursement_claims__status ON reimbursement_claims (tenant_id, status);
CREATE INDEX ix_reimbursement_claims__run ON reimbursement_claims (tenant_id, payroll_run_id) WHERE payroll_run_id IS NOT NULL;
SELECT setup_tenant_table('reimbursement_claims');

CREATE TABLE claim_receipts (
    tenant_id  uuid NOT NULL REFERENCES tenants (id),
    claim_id   uuid NOT NULL REFERENCES reimbursement_claims (id) ON DELETE CASCADE,
    file_id    uuid NOT NULL REFERENCES files (id),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (claim_id, file_id),
    UNIQUE (file_id)
);
SELECT setup_tenant_table('claim_receipts');

INSERT INTO permissions (code, module, description) VALUES
    ('payroll.claim.own', 'payroll', 'Claim back what you spent for the school and follow your claims'),
    ('payroll.claim.manage', 'payroll', 'See staff claims and their receipts, and pay approved claims'),
    ('payroll.claim.approve', 'payroll', 'Approve or reject staff expense claims')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r
JOIN (VALUES
    ('payroll.claim.own', ARRAY['owner','principal','branch_admin','accountant','hr_manager','teacher','class_teacher','receptionist']),
    ('payroll.claim.manage', ARRAY['owner','principal','accountant','hr_manager']),
    ('payroll.claim.approve', ARRAY['owner','principal'])
) AS p(code, roles) ON r.code = ANY(p.roles)
WHERE r.is_system
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code IN ('payroll.claim.own', 'payroll.claim.manage', 'payroll.claim.approve');
DELETE FROM permissions WHERE code IN ('payroll.claim.own', 'payroll.claim.manage', 'payroll.claim.approve');
DROP TABLE IF EXISTS claim_receipts, reimbursement_claims;
