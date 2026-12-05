-- +goose Up
-- 4.2 (D060): library circulation. Issues to students or staff, renewals, returns with overdue fines (students'
-- fines become fee invoices), reservations that hold a returned copy for the borrower.

ALTER TABLE book_copies DROP CONSTRAINT IF EXISTS book_copies_status_check;
ALTER TABLE book_copies ADD CONSTRAINT book_copies_status_check
    CHECK (status IN ('available','issued','on_hold','lost','damaged','withdrawn'));

CREATE TABLE book_issues (
    id               uuid PRIMARY KEY,
    tenant_id        uuid NOT NULL REFERENCES tenants(id),
    branch_id        uuid NOT NULL REFERENCES branches(id),
    copy_id          uuid NOT NULL REFERENCES book_copies(id),
    book_id          uuid NOT NULL REFERENCES books(id),
    student_id       uuid REFERENCES students(id),
    employee_id      uuid REFERENCES employees(id),
    issued_at        timestamptz NOT NULL,
    due_on           date NOT NULL,
    renewals         smallint NOT NULL DEFAULT 0,
    returned_at      timestamptz,
    return_condition text CHECK (return_condition IN ('ok','damaged','lost')),
    fine_minor       bigint NOT NULL DEFAULT 0 CHECK (fine_minor >= 0),
    charge_minor     bigint NOT NULL DEFAULT 0 CHECK (charge_minor >= 0),
    fine_status      text NOT NULL DEFAULT 'none' CHECK (fine_status IN ('none','invoiced','due','collected','waived')),
    fine_invoice_id  uuid REFERENCES invoices(id),
    note             text CHECK (length(note) <= 500),
    issued_by        uuid REFERENCES users(id),
    returned_by      uuid REFERENCES users(id),
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    CHECK ((student_id IS NULL) <> (employee_id IS NULL)),
    CHECK ((returned_at IS NULL) = (return_condition IS NULL))
);
CREATE UNIQUE INDEX ux_book_issues__open_copy ON book_issues (copy_id) WHERE returned_at IS NULL;
CREATE INDEX ix_book_issues__student ON book_issues (tenant_id, student_id) WHERE student_id IS NOT NULL;
CREATE INDEX ix_book_issues__employee ON book_issues (tenant_id, employee_id) WHERE employee_id IS NOT NULL;
CREATE INDEX ix_book_issues__open ON book_issues (tenant_id, due_on) WHERE returned_at IS NULL;
CREATE INDEX ix_book_issues__list ON book_issues (tenant_id, issued_at DESC, id DESC);
CREATE INDEX ix_book_issues__book ON book_issues (tenant_id, book_id, issued_at);
SELECT setup_tenant_table('book_issues');

CREATE TABLE book_reservations (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    branch_id     uuid NOT NULL REFERENCES branches(id),
    book_id       uuid NOT NULL REFERENCES books(id),
    student_id    uuid REFERENCES students(id),
    employee_id   uuid REFERENCES employees(id),
    status        text NOT NULL DEFAULT 'waiting' CHECK (status IN ('waiting','ready','fulfilled','cancelled','expired')),
    copy_id       uuid REFERENCES book_copies(id),
    ready_until   date,
    created_by    uuid REFERENCES users(id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CHECK ((student_id IS NULL) <> (employee_id IS NULL)),
    CHECK ((status = 'ready') = (copy_id IS NOT NULL AND ready_until IS NOT NULL) OR status = 'fulfilled')
);
CREATE INDEX ix_book_reservations__queue ON book_reservations (tenant_id, book_id, branch_id, created_at) WHERE status IN ('waiting','ready');
CREATE UNIQUE INDEX ux_book_reservations__ready_copy ON book_reservations (copy_id) WHERE status = 'ready';
SELECT setup_tenant_table('book_reservations');

INSERT INTO permissions (code, module, description) VALUES
    ('library.circulation.manage', 'library', 'Issue, return and renew library books, take reservations and settle fines')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'library.circulation.manage'
FROM roles r
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code = 'library.circulation.manage';
DELETE FROM permissions WHERE code = 'library.circulation.manage';
DROP TABLE IF EXISTS book_reservations, book_issues;
UPDATE book_copies SET status = 'available' WHERE status = 'on_hold';
ALTER TABLE book_copies DROP CONSTRAINT IF EXISTS book_copies_status_check;
ALTER TABLE book_copies ADD CONSTRAINT book_copies_status_check
    CHECK (status IN ('available','issued','lost','damaged','withdrawn'));
