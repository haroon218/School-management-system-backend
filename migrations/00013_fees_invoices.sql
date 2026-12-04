-- +goose Up
-- M07 invoices: generation batches, invoices and their lines. Issued invoices are immutable (enforced here).

CREATE TABLE invoice_batches (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid NOT NULL REFERENCES branches(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    kind             text NOT NULL CHECK (kind IN ('monthly','installment')),
    period_label     text NOT NULL,
    month            date,      -- monthly: first day of the billed month
    installment_seq  smallint,  -- installment: which installment of the default plan
    issue_date       date NOT NULL,
    due_date         date,      -- monthly override (default: fees.invoice_due_day)
    scope            jsonb NOT NULL DEFAULT '{}',  -- {"class_ids": [...], "section_ids": [...]}
    status           text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','done','failed')),
    total_invoices   int NOT NULL DEFAULT 0,
    total_net_minor  bigint NOT NULL DEFAULT 0,
    skipped          jsonb NOT NULL DEFAULT '[]',  -- [{"student_id":..,"reason":..}]
    error            text,
    created_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    finished_at      timestamptz
);
CREATE INDEX ix_invoice_batches__tenant_created ON invoice_batches (tenant_id, created_at DESC);
CREATE INDEX ix_invoice_batches__branch ON invoice_batches (branch_id);
CREATE INDEX ix_invoice_batches__year ON invoice_batches (academic_year_id);
SELECT setup_tenant_table('invoice_batches');

CREATE TABLE invoices (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid NOT NULL REFERENCES branches(id),
    academic_year_id uuid NOT NULL REFERENCES academic_years(id),
    student_id       uuid NOT NULL REFERENCES students(id),
    enrollment_id    uuid NOT NULL REFERENCES enrollments(id),
    fee_structure_id uuid REFERENCES fee_structures(id),
    batch_id         uuid REFERENCES invoice_batches(id),
    number           text NOT NULL,
    period_label     text NOT NULL,
    issue_date       date NOT NULL,
    due_date         date NOT NULL,
    gross_minor      bigint NOT NULL CHECK (gross_minor >= 0),
    discount_minor   bigint NOT NULL DEFAULT 0 CHECK (discount_minor >= 0),
    fine_minor       bigint NOT NULL DEFAULT 0 CHECK (fine_minor >= 0),
    net_minor        bigint NOT NULL CHECK (net_minor >= 0),
    paid_minor       bigint NOT NULL DEFAULT 0 CHECK (paid_minor >= 0),
    balance_minor    bigint GENERATED ALWAYS AS (net_minor - paid_minor) STORED,
    status           text NOT NULL DEFAULT 'issued'
                     CHECK (status IN ('draft','issued','partially_paid','paid','overdue','void')),
    voided_reason    text,
    voided_by        uuid,
    voided_at        timestamptz,
    version          int NOT NULL DEFAULT 1,
    created_by       uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_invoices__number UNIQUE (tenant_id, number),
    CONSTRAINT ck_invoices__net CHECK (net_minor = gross_minor - discount_minor + fine_minor),
    CONSTRAINT ck_invoices__paid CHECK (paid_minor <= net_minor)
);
-- One live invoice per student per billing period (idempotent generation); a void one can be re-issued.
CREATE UNIQUE INDEX ux_invoices__student_period ON invoices (student_id, academic_year_id, period_label) WHERE status <> 'void';
CREATE INDEX ix_invoices__tenant_status_due ON invoices (tenant_id, status, due_date);
CREATE INDEX ix_invoices__tenant_created ON invoices (tenant_id, created_at DESC, id DESC);
CREATE INDEX ix_invoices__student ON invoices (student_id);
CREATE INDEX ix_invoices__branch ON invoices (branch_id);
CREATE INDEX ix_invoices__year ON invoices (academic_year_id);
CREATE INDEX ix_invoices__enrollment ON invoices (enrollment_id);
CREATE INDEX ix_invoices__structure ON invoices (fee_structure_id);
CREATE INDEX ix_invoices__batch ON invoices (batch_id);
SELECT setup_tenant_table('invoices');

CREATE TABLE invoice_lines (
    id                 uuid PRIMARY KEY,
    tenant_id          uuid NOT NULL REFERENCES tenants(id),
    invoice_id         uuid NOT NULL REFERENCES invoices(id),
    fee_head_id        uuid NOT NULL REFERENCES fee_heads(id),
    description        text NOT NULL,
    gross_minor        bigint NOT NULL CHECK (gross_minor >= 0),
    discount_minor     bigint NOT NULL DEFAULT 0 CHECK (discount_minor >= 0),
    net_minor          bigint NOT NULL CHECK (net_minor >= 0),
    discount_breakdown jsonb NOT NULL DEFAULT '[]',
    sort               int NOT NULL DEFAULT 0,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_invoice_lines__net CHECK (net_minor = gross_minor - discount_minor)
);
CREATE INDEX ix_invoice_lines__invoice ON invoice_lines (invoice_id);
CREATE INDEX ix_invoice_lines__head ON invoice_lines (fee_head_id);
SELECT setup_tenant_table('invoice_lines');

-- Immutability: once issued, amounts and identity never change (payments move paid_minor/status; voiding sets
-- status/void fields). Lines can't be changed or deleted at all.
-- +goose StatementBegin
CREATE FUNCTION invoices_immutable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF OLD.status <> 'draft' AND (
        NEW.gross_minor <> OLD.gross_minor OR NEW.discount_minor <> OLD.discount_minor OR
        NEW.net_minor - NEW.fine_minor <> OLD.net_minor - OLD.fine_minor OR NEW.number <> OLD.number OR
        NEW.student_id <> OLD.student_id OR NEW.period_label <> OLD.period_label OR
        NEW.issue_date <> OLD.issue_date OR NEW.due_date <> OLD.due_date) THEN
        RAISE EXCEPTION 'issued invoice % is immutable', OLD.number USING ERRCODE = 'check_violation';
    END IF;
    IF OLD.status = 'void' AND NEW.status <> 'void' THEN
        RAISE EXCEPTION 'void invoice % cannot be reopened', OLD.number USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION reject_change() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION '% on % is not allowed (financial records are reversed, never edited)', TG_OP, TG_TABLE_NAME
        USING ERRCODE = 'check_violation';
END $$;
-- +goose StatementEnd
CREATE TRIGGER trg_invoices__immutable BEFORE UPDATE ON invoices FOR EACH ROW EXECUTE FUNCTION invoices_immutable();
CREATE TRIGGER trg_invoices__no_delete BEFORE DELETE ON invoices FOR EACH ROW EXECUTE FUNCTION reject_change();
CREATE TRIGGER trg_invoice_lines__frozen BEFORE UPDATE OR DELETE ON invoice_lines FOR EACH ROW EXECUTE FUNCTION reject_change();

-- +goose Down
DROP TABLE IF EXISTS invoice_lines;
DROP TABLE IF EXISTS invoices;
DROP FUNCTION IF EXISTS invoices_immutable();
DROP FUNCTION IF EXISTS reject_change();
DROP TABLE IF EXISTS invoice_batches;
