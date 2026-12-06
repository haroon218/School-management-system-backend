-- +goose Up
-- 4.14 (D075): fixed assets register — tagged assets per branch with cost, salvage and useful life, assigned to
-- a room and/or an employee (with a move history), straight-line depreciation posted monthly to the ledger, and
-- disposal.

CREATE TABLE assets (
    id                    uuid PRIMARY KEY,
    tenant_id             uuid NOT NULL REFERENCES tenants(id),
    branch_id             uuid NOT NULL REFERENCES branches(id),
    asset_tag             text NOT NULL,
    name                  text NOT NULL,
    category              text NOT NULL,
    serial_no             text,
    vendor_id             uuid REFERENCES vendors(id),
    purchase_date         date NOT NULL,
    cost_minor            bigint NOT NULL CHECK (cost_minor > 0),
    salvage_minor         bigint NOT NULL DEFAULT 0 CHECK (salvage_minor >= 0),
    depreciation_method   text NOT NULL CHECK (depreciation_method IN ('straight_line','none')),
    useful_life_months    int CHECK (useful_life_months BETWEEN 1 AND 600),
    room_id               uuid REFERENCES rooms(id),
    employee_id           uuid REFERENCES employees(id),
    status                text NOT NULL CHECK (status IN ('in_use','in_store','under_repair','disposed')),
    disposed_on           date,
    disposal_value_minor  bigint CHECK (disposal_value_minor >= 0),
    disposal_note         text,
    notes                 text,
    created_by            uuid REFERENCES users(id),
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_assets__salvage CHECK (salvage_minor <= cost_minor),
    CONSTRAINT ck_assets__life CHECK ((depreciation_method = 'straight_line') = (useful_life_months IS NOT NULL)),
    CONSTRAINT ck_assets__disposed CHECK ((status = 'disposed') = (disposed_on IS NOT NULL))
);
CREATE UNIQUE INDEX ux_assets__tag ON assets (tenant_id, asset_tag);
CREATE INDEX ix_assets__branch ON assets (tenant_id, branch_id, status);
SELECT setup_tenant_table('assets');

CREATE TABLE asset_moves (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    asset_id     uuid NOT NULL REFERENCES assets(id),
    moved_on     date NOT NULL,
    status       text NOT NULL,
    room_id      uuid REFERENCES rooms(id),
    employee_id  uuid REFERENCES employees(id),
    note         text,
    created_by   uuid REFERENCES users(id),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_asset_moves__asset ON asset_moves (asset_id, created_at);
SELECT setup_tenant_table('asset_moves');

CREATE TABLE asset_depreciation (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    asset_id      uuid NOT NULL REFERENCES assets(id),
    month         date NOT NULL CHECK (extract(day FROM month) = 1),
    amount_minor  bigint NOT NULL CHECK (amount_minor >= 0),
    created_by    uuid REFERENCES users(id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_asset_depreciation__month ON asset_depreciation (asset_id, month);
SELECT setup_tenant_table('asset_depreciation');

ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income','accession',
     'gate_pass','complaint','stock_entry','purchase_order','store_sale','asset'));
INSERT INTO number_sequences (id, tenant_id, branch_id, kind, prefix, padding)
SELECT gen_random_uuid(), b.tenant_id, b.id, 'asset', 'AST-' || CASE WHEN b.is_main THEN '' ELSE b.code || '-' END, 5
FROM branches b
ON CONFLICT DO NOTHING;

ALTER TABLE journal_entries DROP CONSTRAINT IF EXISTS journal_entries_source_type_check;
ALTER TABLE journal_entries ADD CONSTRAINT journal_entries_source_type_check CHECK (source_type IN ('manual','fee_invoice',
    'fee_payment','fee_reversal','fee_credit','payroll','expense','income','closing','reversal','store_sale','depreciation'));

INSERT INTO permissions (code, module, description) VALUES
    ('inventory.assets', 'inventory', 'Register, move and dispose of fixed assets and run depreciation')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'inventory.assets' FROM roles r
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin','accountant')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code = 'inventory.assets';
DELETE FROM permissions WHERE code = 'inventory.assets';
ALTER TABLE journal_entries DROP CONSTRAINT IF EXISTS journal_entries_source_type_check;
ALTER TABLE journal_entries ADD CONSTRAINT journal_entries_source_type_check CHECK (source_type IN ('manual','fee_invoice',
    'fee_payment','fee_reversal','fee_credit','payroll','expense','income','closing','reversal','store_sale'));
DELETE FROM number_sequences WHERE kind = 'asset';
ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income','accession',
     'gate_pass','complaint','stock_entry','purchase_order','store_sale'));
DROP TABLE IF EXISTS asset_depreciation, asset_moves, assets;
