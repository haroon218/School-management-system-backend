-- +goose Up
-- 4.1 (D059): library catalog. Books (titles) are tenant-wide; copies belong to a branch and carry a gap-free
-- accession number from the branch's `accession` sequence.

CREATE TABLE books (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    isbn         text CHECK (isbn ~ '^([0-9]{9}[0-9X]|[0-9]{13})$'),
    title        text NOT NULL CHECK (length(title) BETWEEN 1 AND 300),
    subtitle     text CHECK (length(subtitle) <= 300),
    authors      text[] NOT NULL DEFAULT '{}',
    publisher    text CHECK (length(publisher) <= 200),
    edition      text CHECK (length(edition) <= 50),
    publish_year smallint CHECK (publish_year BETWEEN 1400 AND 2200),
    category     text CHECK (length(category) <= 100),
    language     text CHECK (length(language) <= 50),
    description  text CHECK (length(description) <= 4000),
    created_by   uuid REFERENCES users(id),
    deleted_at   timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_books__isbn ON books (tenant_id, isbn) WHERE isbn IS NOT NULL AND deleted_at IS NULL;
CREATE INDEX ix_books__title_trgm ON books USING gin (title gin_trgm_ops);
CREATE INDEX ix_books__list ON books (tenant_id, created_at DESC, id DESC) WHERE deleted_at IS NULL;
SELECT setup_tenant_table('books');

CREATE TABLE book_copies (
    id            uuid PRIMARY KEY,
    tenant_id     uuid NOT NULL REFERENCES tenants(id),
    book_id       uuid NOT NULL REFERENCES books(id),
    branch_id     uuid NOT NULL REFERENCES branches(id),
    accession_no  text NOT NULL CHECK (length(accession_no) BETWEEN 1 AND 50),
    barcode       text CHECK (length(barcode) BETWEEN 1 AND 100),
    rack          text CHECK (length(rack) <= 50),
    status        text NOT NULL DEFAULT 'available' CHECK (status IN ('available','issued','lost','damaged','withdrawn')),
    price_minor   bigint CHECK (price_minor >= 0),
    acquired_on   date,
    source        text CHECK (source IN ('purchase','donation','other')),
    notes         text CHECK (length(notes) <= 1000),
    created_by    uuid REFERENCES users(id),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT ux_book_copies__accession UNIQUE (tenant_id, accession_no)
);
CREATE UNIQUE INDEX ux_book_copies__barcode ON book_copies (tenant_id, barcode) WHERE barcode IS NOT NULL;
CREATE INDEX ix_book_copies__book ON book_copies (tenant_id, book_id, branch_id);
SELECT setup_tenant_table('book_copies');

-- Accession numbers (ACC-), one sequence per branch like the other kinds.
ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income','accession'));
INSERT INTO number_sequences (id, tenant_id, branch_id, kind, prefix, padding)
SELECT gen_random_uuid(), b.tenant_id, b.id, 'accession', 'ACC-' || CASE WHEN b.is_main THEN '' ELSE b.code || '-' END, 5
FROM branches b
ON CONFLICT DO NOTHING;

INSERT INTO permissions (code, module, description) VALUES
    ('library.catalog.view', 'library', 'Browse the library catalog and its copies'),
    ('library.catalog.manage', 'library', 'Add and edit books and copies in the library catalog')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, p.code
FROM roles r
CROSS JOIN (VALUES ('library.catalog.view'), ('library.catalog.manage')) AS p(code)
WHERE r.is_system AND (r.code IN ('owner','principal','branch_admin')
                       OR (r.code IN ('teacher','class_teacher') AND p.code = 'library.catalog.view'))
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code LIKE 'library.catalog.%';
DELETE FROM permissions WHERE code LIKE 'library.catalog.%';
DELETE FROM number_sequences WHERE kind = 'accession';
ALTER TABLE number_sequences DROP CONSTRAINT IF EXISTS number_sequences_kind_check;
ALTER TABLE number_sequences ADD CONSTRAINT number_sequences_kind_check CHECK (kind IN
    ('admission','invoice','receipt','employee','certificate','voucher','application','credit_note','bill','income'));
DROP TABLE IF EXISTS book_copies, books;
