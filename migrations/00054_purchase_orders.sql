-- +goose Up
-- 4.12b (D073): purchase orders to vendors for items, received into a store in one or more goods receipts.
-- Each receipt is a stock "receive" entry linked to the order and raises a pending expense bill (M14) for the
-- received value, booked to the Inventory account.

CREATE TABLE purchase_orders (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants(id),
    branch_id      uuid NOT NULL REFERENCES branches(id),
    po_no          text NOT NULL,
    vendor_id      uuid NOT NULL REFERENCES vendors(id),
    store_id       uuid NOT NULL REFERENCES inventory_stores(id),
    order_date     date NOT NULL,
    expected_date  date,
    status         text NOT NULL CHECK (status IN ('draft','ordered','partial','received','closed','cancelled')),
    notes          text,
    created_by     uuid REFERENCES users(id),
    ordered_at     timestamptz,
    closed_at      timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_purchase_orders__expected CHECK (expected_date IS NULL OR expected_date >= order_date)
);
CREATE UNIQUE INDEX ux_purchase_orders__no ON purchase_orders (tenant_id, po_no);
CREATE INDEX ix_purchase_orders__date ON purchase_orders (tenant_id, order_date DESC);
SELECT setup_tenant_table('purchase_orders');

CREATE TABLE purchase_order_lines (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    po_id            uuid NOT NULL REFERENCES purchase_orders(id) ON DELETE CASCADE,
    line_no          smallint NOT NULL,
    item_id          uuid NOT NULL REFERENCES inventory_items(id),
    qty              numeric(12,3) NOT NULL CHECK (qty > 0),
    unit_cost_minor  bigint NOT NULL CHECK (unit_cost_minor >= 0),
    received_qty     numeric(12,3) NOT NULL DEFAULT 0 CHECK (received_qty >= 0),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_purchase_order_lines__item ON purchase_order_lines (po_id, item_id);
CREATE INDEX ix_purchase_order_lines__item ON purchase_order_lines (tenant_id, item_id);
SELECT setup_tenant_table('purchase_order_lines');

ALTER TABLE stock_entries
    ADD COLUMN purchase_order_id uuid REFERENCES purchase_orders(id),
    ADD COLUMN bill_id uuid REFERENCES expense_bills(id);
CREATE INDEX ix_stock_entries__po ON stock_entries (purchase_order_id) WHERE purchase_order_id IS NOT NULL;

ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income','accession',
     'gate_pass','complaint','stock_entry','purchase_order'));
INSERT INTO number_sequences (id, tenant_id, branch_id, kind, prefix, padding)
SELECT gen_random_uuid(), b.tenant_id, b.id, 'purchase_order', 'PO-' || CASE WHEN b.is_main THEN '' ELSE b.code || '-' END, 5
FROM branches b
ON CONFLICT DO NOTHING;

INSERT INTO permissions (code, module, description) VALUES
    ('inventory.purchase', 'inventory', 'Raise, place, cancel and close purchase orders')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'inventory.purchase' FROM roles r
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin','accountant')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code = 'inventory.purchase';
DELETE FROM permissions WHERE code = 'inventory.purchase';
DELETE FROM number_sequences WHERE kind = 'purchase_order';
ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income','accession',
     'gate_pass','complaint','stock_entry'));
DROP INDEX IF EXISTS ix_stock_entries__po;
ALTER TABLE stock_entries DROP COLUMN IF EXISTS bill_id, DROP COLUMN IF EXISTS purchase_order_id;
DROP TABLE IF EXISTS purchase_order_lines, purchase_orders;
