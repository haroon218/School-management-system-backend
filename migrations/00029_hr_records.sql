-- +goose Up
-- Staff records (3.2, D048): contract history, typed documents and exits with a settlement flag.
CREATE TABLE employee_contracts (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    employee_id   uuid NOT NULL REFERENCES employees(id),
    type          text NOT NULL CHECK (type IN ('permanent','contract','visiting','probation')),
    start_date    date NOT NULL,
    end_date      date,
    salary_minor  bigint CHECK (salary_minor >= 0),
    terms         text CHECK (length(terms) <= 4000),
    file_id       uuid REFERENCES files(id),
    created_by    uuid,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ck_employee_contracts__dates CHECK (end_date IS NULL OR end_date >= start_date)
);
CREATE INDEX ix_employee_contracts__employee ON employee_contracts (tenant_id, employee_id, start_date);
CREATE UNIQUE INDEX ux_employee_contracts__file ON employee_contracts (file_id) WHERE file_id IS NOT NULL;
SELECT setup_tenant_table('employee_contracts');

CREATE TABLE employee_documents (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    employee_id  uuid NOT NULL REFERENCES employees(id),
    type         text NOT NULL,
    file_id      uuid NOT NULL REFERENCES files(id),
    verified_by  uuid,
    verified_at  timestamptz,
    created_by   uuid,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_employee_documents__employee ON employee_documents (tenant_id, employee_id);
CREATE UNIQUE INDEX ux_employee_documents__file ON employee_documents (file_id);
SELECT setup_tenant_table('employee_documents');

CREATE TABLE employee_exits (
    id                 uuid PRIMARY KEY,
    tenant_id          uuid NOT NULL REFERENCES tenants(id),
    employee_id        uuid NOT NULL REFERENCES employees(id),
    kind               text NOT NULL CHECK (kind IN ('resignation','termination','retirement','contract_end','death','other')),
    notice_date        date,
    last_working_day   date NOT NULL,
    reason             text CHECK (length(reason) <= 2000),
    previous_status    text NOT NULL,
    settlement_status  text NOT NULL DEFAULT 'pending' CHECK (settlement_status IN ('pending','settled','waived')),
    settlement_note    text CHECK (length(settlement_note) <= 1000),
    settled_by         uuid,
    settled_at         timestamptz,
    recorded_by        uuid,
    created_at         timestamptz NOT NULL DEFAULT now(),
    updated_at         timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_employee_exits__employee UNIQUE (tenant_id, employee_id),
    CONSTRAINT ck_employee_exits__notice CHECK (notice_date IS NULL OR notice_date <= last_working_day)
);
SELECT setup_tenant_table('employee_exits');

-- Contracts that already exist as employees get none: history starts with the first contract recorded.

-- +goose Down
DROP TABLE IF EXISTS employee_exits;
DROP TABLE IF EXISTS employee_documents;
DROP TABLE IF EXISTS employee_contracts;
