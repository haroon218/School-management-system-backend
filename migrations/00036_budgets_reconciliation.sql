-- +goose Up
-- 3.9 (D055): budgets with variance, bank reconciliation. Reports are computed from the journal.

CREATE TABLE budgets (
    id             uuid PRIMARY KEY,
    tenant_id      uuid NOT NULL REFERENCES tenants(id),
    fiscal_year_id uuid NOT NULL REFERENCES fiscal_years(id),
    branch_id      uuid REFERENCES branches(id),
    name           text NOT NULL CHECK (length(name) BETWEEN 1 AND 120),
    notes          text CHECK (length(notes) <= 500),
    created_by     uuid REFERENCES users(id),
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_budgets__name ON budgets (tenant_id, fiscal_year_id, lower(name));
SELECT setup_tenant_table('budgets');

CREATE TABLE budget_lines (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    budget_id    uuid NOT NULL REFERENCES budgets(id) ON DELETE CASCADE,
    account_id   uuid NOT NULL REFERENCES accounts(id),
    amount_minor bigint NOT NULL CHECK (amount_minor >= 0),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_budget_lines__account UNIQUE (budget_id, account_id)
);
SELECT setup_tenant_table('budget_lines');

-- A bank reconciliation ticks posted lines on a bank or cash account off against a statement.
CREATE TABLE bank_reconciliations (
    id                      uuid PRIMARY KEY,
    tenant_id               uuid NOT NULL REFERENCES tenants(id),
    account_id              uuid NOT NULL REFERENCES accounts(id),
    statement_date          date NOT NULL,
    statement_balance_minor bigint NOT NULL,
    opening_balance_minor   bigint NOT NULL,
    status                  text NOT NULL DEFAULT 'open' CHECK (status IN ('open','completed')),
    created_by              uuid REFERENCES users(id),
    completed_by            uuid REFERENCES users(id),
    completed_at            timestamptz,
    created_at              timestamptz NOT NULL DEFAULT now(),
    updated_at              timestamptz NOT NULL DEFAULT now()
);
-- At most one open reconciliation per account.
CREATE UNIQUE INDEX ux_bank_reconciliations__open ON bank_reconciliations (tenant_id, account_id) WHERE status = 'open';
CREATE INDEX ix_bank_reconciliations__account ON bank_reconciliations (tenant_id, account_id, statement_date DESC);
SELECT setup_tenant_table('bank_reconciliations');

CREATE TABLE bank_reconciliation_items (
    id                uuid PRIMARY KEY,
    tenant_id         uuid NOT NULL REFERENCES tenants(id),
    reconciliation_id uuid NOT NULL REFERENCES bank_reconciliations(id) ON DELETE CASCADE,
    journal_line_id   uuid NOT NULL REFERENCES journal_lines(id),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    -- A line is cleared once.
    CONSTRAINT ux_bank_reconciliation_items__line UNIQUE (tenant_id, journal_line_id)
);
CREATE INDEX ix_bank_reconciliation_items__rec ON bank_reconciliation_items (reconciliation_id);
SELECT setup_tenant_table('bank_reconciliation_items');

-- +goose Down
DROP TABLE IF EXISTS bank_reconciliation_items, bank_reconciliations, budget_lines, budgets;
