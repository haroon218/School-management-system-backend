-- +goose Up
-- 3.8 (D054): bank and cash accounts, vendors, expense bills with approval and payments, other income.

-- Bank and cash accounts are ledger accounts flagged with how money is held.
ALTER TABLE accounts
    ADD COLUMN money_kind     text CHECK (money_kind IN ('cash','bank')),
    ADD COLUMN bank_name      text CHECK (length(bank_name) <= 120),
    ADD COLUMN account_number text CHECK (length(account_number) <= 40),
    ADD CONSTRAINT ck_accounts__money CHECK (money_kind IS NULL OR (type = 'asset' AND NOT is_group));
UPDATE accounts SET money_kind = 'cash' WHERE system_key = 'cash';
UPDATE accounts SET money_kind = 'bank' WHERE system_key = 'bank';

CREATE TABLE vendors (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    name        text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    contact     text CHECK (length(contact) <= 120),
    phone       text CHECK (length(phone) <= 30),
    email       text CHECK (length(email) <= 254),
    tax_number  text CHECK (length(tax_number) <= 40),
    address     text CHECK (length(address) <= 300),
    is_active   boolean NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_vendors__name ON vendors (tenant_id, lower(name));
SELECT setup_tenant_table('vendors');

CREATE TABLE expense_bills (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants(id),
    branch_id      uuid NOT NULL REFERENCES branches(id),
    vendor_id      uuid REFERENCES vendors(id),
    number         text NOT NULL,
    bill_date      date NOT NULL,
    due_date       date,
    reference      text CHECK (length(reference) <= 60),
    memo           text CHECK (length(memo) <= 500),
    total_minor    bigint NOT NULL CHECK (total_minor > 0),
    paid_minor     bigint NOT NULL DEFAULT 0 CHECK (paid_minor >= 0),
    status         text NOT NULL DEFAULT 'draft'
                   CHECK (status IN ('draft','pending','approved','rejected','void')),
    reject_reason  text CHECK (length(reject_reason) <= 500),
    journal_entry_id uuid REFERENCES journal_entries(id),
    created_by     uuid REFERENCES users(id),
    submitted_at   timestamptz,
    decided_by     uuid REFERENCES users(id),
    decided_at     timestamptz,
    voided_at      timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_expense_bills__number UNIQUE (tenant_id, number),
    CONSTRAINT ck_expense_bills__paid CHECK (paid_minor <= total_minor)
);
CREATE INDEX ix_expense_bills__list ON expense_bills (tenant_id, bill_date DESC, id DESC);
CREATE INDEX ix_expense_bills__vendor ON expense_bills (tenant_id, vendor_id);
SELECT setup_tenant_table('expense_bills');

CREATE TABLE expense_bill_lines (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    bill_id      uuid NOT NULL REFERENCES expense_bills(id) ON DELETE CASCADE,
    line_no      smallint NOT NULL,
    account_id   uuid NOT NULL REFERENCES accounts(id),
    description  text CHECK (length(description) <= 300),
    amount_minor bigint NOT NULL CHECK (amount_minor > 0),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_expense_bill_lines__bill ON expense_bill_lines (bill_id, line_no);
SELECT setup_tenant_table('expense_bill_lines');

CREATE TABLE expense_payments (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    bill_id          uuid NOT NULL REFERENCES expense_bills(id),
    money_account_id uuid NOT NULL REFERENCES accounts(id),
    paid_on          date NOT NULL,
    amount_minor     bigint NOT NULL CHECK (amount_minor > 0),
    reference        text CHECK (length(reference) <= 60),
    status           text NOT NULL DEFAULT 'posted' CHECK (status IN ('posted','void')),
    journal_entry_id uuid REFERENCES journal_entries(id),
    created_by       uuid REFERENCES users(id),
    voided_at        timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_expense_payments__bill ON expense_payments (bill_id);
SELECT setup_tenant_table('expense_payments');

CREATE TABLE income_receipts (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    branch_id         uuid NOT NULL REFERENCES branches(id),
    number            text NOT NULL,
    received_on       date NOT NULL,
    income_account_id uuid NOT NULL REFERENCES accounts(id),
    money_account_id  uuid NOT NULL REFERENCES accounts(id),
    amount_minor      bigint NOT NULL CHECK (amount_minor > 0),
    received_from     text CHECK (length(received_from) <= 120),
    reference         text CHECK (length(reference) <= 60),
    memo              text CHECK (length(memo) <= 500),
    status            text NOT NULL DEFAULT 'posted' CHECK (status IN ('posted','void')),
    journal_entry_id  uuid REFERENCES journal_entries(id),
    created_by        uuid REFERENCES users(id),
    voided_at         timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_income_receipts__number UNIQUE (tenant_id, number)
);
CREATE INDEX ix_income_receipts__list ON income_receipts (tenant_id, received_on DESC, id DESC);
SELECT setup_tenant_table('income_receipts');

-- Number sequences for bills (BIL-) and income receipts (INC-).
ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income'));
INSERT INTO number_sequences (id, tenant_id, branch_id, kind, prefix, padding)
SELECT gen_random_uuid(), b.tenant_id, b.id, k.kind, k.prefix || CASE WHEN b.is_main THEN '' ELSE b.code || '-' END, 5
FROM branches b CROSS JOIN (VALUES ('bill','BIL-'), ('income','INC-')) AS k(kind, prefix)
ON CONFLICT DO NOTHING;

INSERT INTO permissions (code, module, description) VALUES
    ('accounts.expense.manage', 'accounts', 'Record bills, vendors, bill payments and other income; manage bank and cash accounts'),
    ('accounts.expense.approve', 'accounts', 'Approve, reject and void expense bills')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r
CROSS JOIN (VALUES ('accounts.expense.manage'), ('accounts.expense.approve')) AS p(code)
WHERE r.is_system AND (r.code IN ('owner','principal') OR (r.code = 'accountant' AND p.code = 'accounts.expense.manage'))
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code IN ('accounts.expense.manage','accounts.expense.approve');
DELETE FROM permissions WHERE code IN ('accounts.expense.manage','accounts.expense.approve');
DELETE FROM number_sequences WHERE kind IN ('bill','income');
DROP TABLE IF EXISTS income_receipts, expense_payments, expense_bill_lines, expense_bills, vendors;
ALTER TABLE accounts DROP CONSTRAINT IF EXISTS ck_accounts__money, DROP COLUMN IF EXISTS money_kind,
    DROP COLUMN IF EXISTS bank_name, DROP COLUMN IF EXISTS account_number;
