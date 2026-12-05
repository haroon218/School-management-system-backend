-- +goose Up
-- Accounting core (3.6, D052): chart of accounts, fiscal years with period locks, double-entry journals.
CREATE TABLE fiscal_years (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    name            text NOT NULL CHECK (length(name) BETWEEN 1 AND 40),
    start_date      date NOT NULL,
    end_date        date NOT NULL,
    status          text NOT NULL DEFAULT 'open' CHECK (status IN ('open','closed')),
    -- Journals dated on or before this day can't be posted (a closed month); NULL = nothing locked.
    locked_through  date,
    closed_at       timestamptz,
    closed_by       uuid,
    created_by      uuid,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_fiscal_years__range CHECK (end_date > start_date),
    CONSTRAINT ck_fiscal_years__lock CHECK (locked_through IS NULL OR locked_through BETWEEN start_date AND end_date),
    CONSTRAINT ux_fiscal_years__start UNIQUE (tenant_id, start_date)
);
SELECT setup_tenant_table('fiscal_years');

CREATE TABLE accounts (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    parent_id    uuid REFERENCES accounts(id),
    code         text NOT NULL CHECK (code ~ '^[A-Za-z0-9.-]{1,20}$'),
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    type         text NOT NULL CHECK (type IN ('asset','liability','equity','income','expense')),
    is_group     boolean NOT NULL DEFAULT false,
    -- Stable handle for accounts that other modules post to (cash, fee_income, salaries_payable, ...).
    system_key   text,
    is_active    boolean NOT NULL DEFAULT true,
    description  text CHECK (length(description) <= 300),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_accounts__code UNIQUE (tenant_id, code),
    CONSTRAINT ux_accounts__system_key UNIQUE (tenant_id, system_key)
);
CREATE INDEX ix_accounts__parent ON accounts (tenant_id, parent_id);
SELECT setup_tenant_table('accounts');

CREATE TABLE journal_entries (
    id              uuid PRIMARY KEY,
    tenant_id       uuid NOT NULL REFERENCES tenants(id),
    branch_id       uuid NOT NULL REFERENCES branches(id),
    fiscal_year_id  uuid NOT NULL REFERENCES fiscal_years(id),
    number          text,                       -- given when posted
    date            date NOT NULL,
    source_type     text NOT NULL CHECK (source_type IN ('manual','fee_invoice','fee_payment','fee_reversal',
                        'fee_credit','payroll','expense','income','closing','reversal')),
    source_id       uuid,
    memo            text CHECK (length(memo) <= 500),
    status          text NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','pending','posted','rejected','reversed')),
    total_minor     bigint NOT NULL DEFAULT 0 CHECK (total_minor >= 0),
    reversal_of     uuid REFERENCES journal_entries(id),
    reversed_by     uuid REFERENCES journal_entries(id),
    created_by      uuid,
    submitted_at    timestamptz,
    decided_by      uuid,
    decided_at      timestamptz,
    reject_reason   text CHECK (length(reject_reason) <= 500),
    posted_at       timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_journal_entries__number ON journal_entries (tenant_id, number) WHERE number IS NOT NULL;
CREATE INDEX ix_journal_entries__date ON journal_entries (tenant_id, date DESC, id DESC);
CREATE INDEX ix_journal_entries__source ON journal_entries (tenant_id, source_type, source_id) WHERE source_id IS NOT NULL;
SELECT setup_tenant_table('journal_entries');

CREATE TABLE journal_lines (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    journal_entry_id  uuid NOT NULL REFERENCES journal_entries(id) ON DELETE CASCADE,
    line_no           smallint NOT NULL,
    account_id        uuid NOT NULL REFERENCES accounts(id),
    debit_minor       bigint NOT NULL DEFAULT 0 CHECK (debit_minor >= 0),
    credit_minor      bigint NOT NULL DEFAULT 0 CHECK (credit_minor >= 0),
    memo              text CHECK (length(memo) <= 200),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_journal_lines__one_side CHECK ((debit_minor > 0) <> (credit_minor > 0)),
    CONSTRAINT ux_journal_lines__no UNIQUE (journal_entry_id, line_no)
);
CREATE INDEX ix_journal_lines__account ON journal_lines (tenant_id, account_id);
SELECT setup_tenant_table('journal_lines');

-- Posted journals are immutable: the only change allowed is marking one reversed (pointing at its reversal).
-- +goose StatementBegin
CREATE FUNCTION journal_entries_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        IF OLD.status IN ('posted','reversed') THEN
            RAISE EXCEPTION 'posted journal % cannot be deleted; reverse it', OLD.number USING ERRCODE = 'check_violation';
        END IF;
        RETURN OLD;
    END IF;
    IF OLD.status = 'reversed' OR (OLD.status = 'posted' AND (
        NEW.status <> 'reversed' OR NEW.reversed_by IS NULL OR NEW.number IS DISTINCT FROM OLD.number OR
        NEW.date <> OLD.date OR NEW.branch_id <> OLD.branch_id OR NEW.total_minor <> OLD.total_minor OR
        NEW.memo IS DISTINCT FROM OLD.memo OR NEW.fiscal_year_id <> OLD.fiscal_year_id)) THEN
        RAISE EXCEPTION 'posted journal % is immutable', OLD.number USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER trg_journal_entries_immutable BEFORE UPDATE OR DELETE ON journal_entries
    FOR EACH ROW EXECUTE FUNCTION journal_entries_immutable();

-- +goose StatementBegin
CREATE FUNCTION journal_lines_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE st text;
BEGIN
    SELECT status INTO st FROM journal_entries WHERE id = COALESCE(NEW.journal_entry_id, OLD.journal_entry_id);
    IF st IN ('posted','reversed') THEN
        RAISE EXCEPTION 'lines of a posted journal cannot change' USING ERRCODE = 'check_violation';
    END IF;
    RETURN COALESCE(NEW, OLD);
END $$;
-- +goose StatementEnd
CREATE TRIGGER trg_journal_lines_immutable BEFORE INSERT OR UPDATE OR DELETE ON journal_lines
    FOR EACH ROW EXECUTE FUNCTION journal_lines_immutable();

-- Σ debit = Σ credit = total, with at least two lines, for every posted journal; checked at commit.
-- +goose StatementBegin
CREATE FUNCTION journal_entries_balanced() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE d bigint; c bigint; n int;
BEGIN
    IF NEW.status <> 'posted' THEN RETURN NULL; END IF;
    SELECT COALESCE(sum(debit_minor), 0), COALESCE(sum(credit_minor), 0), count(*) INTO d, c, n
    FROM journal_lines WHERE journal_entry_id = NEW.id;
    IF d <> c OR n < 2 OR d <> NEW.total_minor OR d = 0 THEN
        RAISE EXCEPTION 'journal % is not balanced (debit %, credit %, % lines)', NEW.number, d, c, n
            USING ERRCODE = 'check_violation';
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE CONSTRAINT TRIGGER trg_journal_entries_balanced AFTER INSERT OR UPDATE ON journal_entries
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION journal_entries_balanced();

INSERT INTO permissions (code, module, description) VALUES
    ('accounts.ledger.view', 'accounts', 'View the chart of accounts, journals, ledgers and the trial balance'),
    ('accounts.setup.manage', 'accounts', 'Manage the chart of accounts and fiscal years; lock months and close years'),
    ('accounts.journal.create', 'accounts', 'Draft and submit manual journal vouchers'),
    ('accounts.journal.approve', 'accounts', 'Approve, reject and reverse journal vouchers')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r
CROSS JOIN (VALUES ('accounts.ledger.view'), ('accounts.setup.manage'), ('accounts.journal.create'),
                   ('accounts.journal.approve')) AS p(code)
WHERE r.is_system AND (r.code IN ('owner','principal') OR (r.code = 'accountant' AND p.code <> 'accounts.journal.approve'))
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'accounts.%';
DELETE FROM permissions WHERE code LIKE 'accounts.%';
DROP TABLE IF EXISTS journal_lines, journal_entries, accounts, fiscal_years;
DROP FUNCTION IF EXISTS journal_entries_balanced(), journal_lines_immutable(), journal_entries_immutable();
