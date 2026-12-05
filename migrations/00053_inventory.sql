-- +goose Up
-- 4.12a (D072): inventory — categories, units, items, stores, stock entries (receive, issue, transfer,
-- adjust, return) with their movements, and a running balance per store and item at moving average cost.

CREATE TABLE inventory_categories (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    name        text NOT NULL,
    active      boolean NOT NULL DEFAULT true,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_inventory_categories__name ON inventory_categories (tenant_id, lower(name));
SELECT setup_tenant_table('inventory_categories');

CREATE TABLE inventory_units (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    name        text NOT NULL,
    symbol      text NOT NULL,
    decimals    boolean NOT NULL DEFAULT false,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_inventory_units__name ON inventory_units (tenant_id, lower(name));
SELECT setup_tenant_table('inventory_units');

CREATE TABLE inventory_items (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    category_id       uuid REFERENCES inventory_categories(id),
    unit_id           uuid NOT NULL REFERENCES inventory_units(id),
    name              text NOT NULL,
    sku               text,
    description       text,
    reorder_level     numeric(12,3) CHECK (reorder_level >= 0),
    is_saleable       boolean NOT NULL DEFAULT false,
    sale_price_minor  bigint CHECK (sale_price_minor >= 0),
    active            boolean NOT NULL DEFAULT true,
    created_by        uuid REFERENCES users(id),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_inventory_items__name ON inventory_items (tenant_id, lower(name));
CREATE UNIQUE INDEX ux_inventory_items__sku ON inventory_items (tenant_id, lower(sku)) WHERE sku IS NOT NULL;
SELECT setup_tenant_table('inventory_items');

CREATE TABLE inventory_stores (
    id                  uuid PRIMARY KEY,
    tenant_id           uuid NOT NULL REFERENCES tenants(id),
    branch_id           uuid NOT NULL REFERENCES branches(id),
    name                text NOT NULL,
    location            text,
    keeper_employee_id  uuid REFERENCES employees(id),
    active              boolean NOT NULL DEFAULT true,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_inventory_stores__name ON inventory_stores (tenant_id, branch_id, lower(name));
SELECT setup_tenant_table('inventory_stores');

CREATE TABLE stock_entries (
    id                     uuid PRIMARY KEY,
    tenant_id              uuid NOT NULL REFERENCES tenants(id),
    branch_id              uuid NOT NULL REFERENCES branches(id),
    entry_no               text NOT NULL,
    type                   text NOT NULL CHECK (type IN ('receive','issue','transfer','adjust','return')),
    store_id               uuid NOT NULL REFERENCES inventory_stores(id),
    to_store_id            uuid REFERENCES inventory_stores(id),
    entry_date             date NOT NULL,
    issued_to_employee_id  uuid REFERENCES employees(id),
    issued_to              text,
    reference              text,
    notes                  text,
    created_by             uuid REFERENCES users(id),
    created_at             timestamptz NOT NULL DEFAULT now(),
    updated_at             timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_stock_entries__transfer CHECK ((type = 'transfer') = (to_store_id IS NOT NULL) AND to_store_id IS DISTINCT FROM store_id)
);
CREATE UNIQUE INDEX ux_stock_entries__no ON stock_entries (tenant_id, entry_no);
CREATE INDEX ix_stock_entries__date ON stock_entries (tenant_id, entry_date DESC);
SELECT setup_tenant_table('stock_entries');

CREATE TABLE stock_movements (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    entry_id         uuid NOT NULL REFERENCES stock_entries(id),
    store_id         uuid NOT NULL REFERENCES inventory_stores(id),
    item_id          uuid NOT NULL REFERENCES inventory_items(id),
    moved_on         date NOT NULL,
    qty              numeric(12,3) NOT NULL CHECK (qty <> 0),
    unit_cost_minor  bigint NOT NULL CHECK (unit_cost_minor >= 0),
    value_minor      bigint NOT NULL,
    balance_qty      numeric(12,3) NOT NULL CHECK (balance_qty >= 0),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_stock_movements__item ON stock_movements (tenant_id, item_id, store_id, created_at);
CREATE INDEX ix_stock_movements__entry ON stock_movements (entry_id);
SELECT setup_tenant_table('stock_movements');

CREATE TABLE stock_balances (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    store_id     uuid NOT NULL REFERENCES inventory_stores(id),
    item_id      uuid NOT NULL REFERENCES inventory_items(id),
    qty          numeric(12,3) NOT NULL DEFAULT 0 CHECK (qty >= 0),
    value_minor  bigint NOT NULL DEFAULT 0 CHECK (value_minor >= 0),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_stock_balances__slot ON stock_balances (store_id, item_id);
CREATE INDEX ix_stock_balances__item ON stock_balances (tenant_id, item_id);
SELECT setup_tenant_table('stock_balances');

ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income','accession',
     'gate_pass','complaint','stock_entry'));
INSERT INTO number_sequences (id, tenant_id, branch_id, kind, prefix, padding)
SELECT gen_random_uuid(), b.tenant_id, b.id, 'stock_entry', 'STK-' || CASE WHEN b.is_main THEN '' ELSE b.code || '-' END, 5
FROM branches b
ON CONFLICT DO NOTHING;

INSERT INTO permissions (code, module, description) VALUES
    ('inventory.view', 'inventory', 'See items, stores and stock'),
    ('inventory.manage', 'inventory', 'Set up items, categories, units and stores'),
    ('inventory.stock', 'inventory', 'Receive, issue, transfer and adjust stock')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r CROSS JOIN (VALUES ('inventory.view'), ('inventory.manage'), ('inventory.stock')) AS p(code)
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin')
ON CONFLICT DO NOTHING;
INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'inventory.view' FROM roles r WHERE r.is_system AND r.code = 'accountant'
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'inventory.%';
DELETE FROM permissions WHERE code LIKE 'inventory.%';
DELETE FROM number_sequences WHERE kind = 'stock_entry';
ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income','accession',
     'gate_pass','complaint'));
DROP TABLE IF EXISTS stock_balances, stock_movements, stock_entries, inventory_stores, inventory_items, inventory_units,
    inventory_categories;
