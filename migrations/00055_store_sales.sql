-- +goose Up
-- 4.13 (D074): the school store sells saleable items (uniforms, books, stationery) to students. Each sale issues
-- the stock from a store and is either paid in cash (posted Dr Cash / Cr Store sales) or charged to the
-- student's fee account as a one-line invoice.

CREATE TABLE store_sales (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    branch_id     uuid NOT NULL REFERENCES branches(id),
    sale_no       text NOT NULL,
    store_id      uuid NOT NULL REFERENCES inventory_stores(id),
    student_id    uuid REFERENCES students(id),
    buyer_name    text,
    sale_date     date NOT NULL,
    payment       text NOT NULL CHECK (payment IN ('cash','fee_ledger')),
    total_minor   bigint NOT NULL CHECK (total_minor >= 0),
    entry_id      uuid NOT NULL REFERENCES stock_entries(id),
    invoice_id    uuid REFERENCES invoices(id),
    notes         text,
    created_by    uuid REFERENCES users(id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_store_sales__buyer CHECK (student_id IS NOT NULL OR buyer_name IS NOT NULL),
    CONSTRAINT ck_store_sales__ledger CHECK (payment = 'cash' OR (student_id IS NOT NULL AND invoice_id IS NOT NULL))
);
CREATE UNIQUE INDEX ux_store_sales__no ON store_sales (tenant_id, sale_no);
CREATE INDEX ix_store_sales__date ON store_sales (tenant_id, sale_date DESC);
CREATE INDEX ix_store_sales__student ON store_sales (tenant_id, student_id) WHERE student_id IS NOT NULL;
SELECT setup_tenant_table('store_sales');

CREATE TABLE store_sale_lines (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    sale_id           uuid NOT NULL REFERENCES store_sales(id),
    line_no           smallint NOT NULL,
    item_id           uuid NOT NULL REFERENCES inventory_items(id),
    qty               numeric(12,3) NOT NULL CHECK (qty > 0),
    unit_price_minor  bigint NOT NULL CHECK (unit_price_minor >= 0),
    amount_minor      bigint NOT NULL CHECK (amount_minor >= 0),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_store_sale_lines__item ON store_sale_lines (sale_id, item_id);
SELECT setup_tenant_table('store_sale_lines');

ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income','accession',
     'gate_pass','complaint','stock_entry','purchase_order','store_sale'));
INSERT INTO number_sequences (id, tenant_id, branch_id, kind, prefix, padding)
SELECT gen_random_uuid(), b.tenant_id, b.id, 'store_sale', 'SAL-' || CASE WHEN b.is_main THEN '' ELSE b.code || '-' END, 5
FROM branches b
ON CONFLICT DO NOTHING;

ALTER TABLE journal_entries DROP CONSTRAINT IF EXISTS journal_entries_source_type_check;
ALTER TABLE journal_entries ADD CONSTRAINT journal_entries_source_type_check CHECK (source_type IN ('manual','fee_invoice',
    'fee_payment','fee_reversal','fee_credit','payroll','expense','income','closing','reversal','store_sale'));

INSERT INTO permissions (code, module, description) VALUES
    ('inventory.sell', 'inventory', 'Sell store items to students for cash or on the fee account')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'inventory.sell' FROM roles r
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin','accountant')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code = 'inventory.sell';
DELETE FROM permissions WHERE code = 'inventory.sell';
DELETE FROM number_sequences WHERE kind = 'store_sale';
ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income','accession',
     'gate_pass','complaint','stock_entry','purchase_order'));
ALTER TABLE journal_entries DROP CONSTRAINT IF EXISTS journal_entries_source_type_check;
ALTER TABLE journal_entries ADD CONSTRAINT journal_entries_source_type_check CHECK (source_type IN ('manual','fee_invoice',
    'fee_payment','fee_reversal','fee_credit','payroll','expense','income','closing','reversal'));
DROP TABLE IF EXISTS store_sale_lines, store_sales;
