-- M16 Library (4.1 catalog, D059).

-- name: LbInsertBook :exec
INSERT INTO books (id, tenant_id, isbn, title, subtitle, authors, publisher, edition, publish_year, category, language,
                   description, created_by)
VALUES (@id, @tenant_id, sqlc.narg(isbn), @title, sqlc.narg(subtitle), @authors, sqlc.narg(publisher), sqlc.narg(edition),
        sqlc.narg(publish_year), sqlc.narg(category), sqlc.narg(language), sqlc.narg(description), @created_by);

-- name: LbUpdateBook :exec
UPDATE books SET isbn = sqlc.narg(isbn), title = @title, subtitle = sqlc.narg(subtitle), authors = @authors,
    publisher = sqlc.narg(publisher), edition = sqlc.narg(edition), publish_year = sqlc.narg(publish_year),
    category = sqlc.narg(category), language = sqlc.narg(language), description = sqlc.narg(description)
WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: LbDeleteBook :exec
UPDATE books SET deleted_at = now() WHERE tenant_id = @tenant_id AND id = @id;

-- name: LbWithdrawCopies :exec
UPDATE book_copies SET status = 'withdrawn' WHERE tenant_id = @tenant_id AND book_id = @book_id AND status <> 'withdrawn';

-- name: LbIsbnTaken :one
SELECT EXISTS (SELECT 1 FROM books WHERE tenant_id = @tenant_id AND isbn = @isbn AND deleted_at IS NULL
               AND id <> sqlc.narg(except_id)::uuid IS NOT FALSE)::bool;

-- name: LbBook :one
SELECT b.*, COALESCE(u.full_name, '')::text AS created_by_name
FROM books b LEFT JOIN users u ON u.id = b.created_by
WHERE b.tenant_id = @tenant_id AND b.id = @id AND b.deleted_at IS NULL;

-- name: LbBookList :many
-- Titles, newest first, with copy counts in the caller's branches (branch_ids NULL = all). q matches the title
-- (substring or trigram), an author, the ISBN, or a copy's accession number or barcode.
SELECT b.id, b.isbn, b.title, b.subtitle, b.authors, b.publisher, b.publish_year, b.category, b.language, b.created_at,
       (SELECT count(*) FROM book_copies c WHERE c.book_id = b.id AND c.status <> 'withdrawn'
          AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR c.branch_id = ANY(sqlc.narg(branch_ids)::uuid[])))::int AS copies,
       (SELECT count(*) FROM book_copies c WHERE c.book_id = b.id AND c.status = 'available'
          AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR c.branch_id = ANY(sqlc.narg(branch_ids)::uuid[])))::int AS available
FROM books b
WHERE b.tenant_id = @tenant_id AND b.deleted_at IS NULL
  AND (sqlc.narg(category)::text IS NULL OR b.category = sqlc.narg(category)::text)
  AND (sqlc.narg(q)::text IS NULL
       OR b.title ILIKE '%' || sqlc.narg(q)::text || '%'
       OR b.title % sqlc.narg(q)::text
       OR b.isbn = regexp_replace(upper(sqlc.narg(q)::text), '[^0-9X]', '', 'g')
       OR EXISTS (SELECT 1 FROM unnest(b.authors) a WHERE a ILIKE '%' || sqlc.narg(q)::text || '%')
       OR EXISTS (SELECT 1 FROM book_copies c WHERE c.book_id = b.id
                  AND (upper(c.accession_no) = upper(sqlc.narg(q)::text) OR c.barcode = sqlc.narg(q)::text)))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR EXISTS (SELECT 1 FROM book_copies c WHERE c.book_id = b.id
       AND c.branch_id = sqlc.narg(branch_id)::uuid AND c.status <> 'withdrawn'))
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL OR (b.created_at, b.id) < (sqlc.narg(cursor_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY b.created_at DESC, b.id DESC
LIMIT @lim;

-- name: LbCategories :many
SELECT DISTINCT category::text FROM books
WHERE tenant_id = @tenant_id AND deleted_at IS NULL AND category IS NOT NULL
ORDER BY 1;

-- name: LbInsertCopy :exec
INSERT INTO book_copies (id, tenant_id, book_id, branch_id, accession_no, barcode, rack, price_minor, acquired_on, source,
                         notes, created_by)
VALUES (@id, @tenant_id, @book_id, @branch_id, @accession_no, sqlc.narg(barcode), sqlc.narg(rack), sqlc.narg(price_minor),
        sqlc.narg(acquired_on), sqlc.narg(source), sqlc.narg(notes), @created_by);

-- name: LbUpdateCopy :exec
UPDATE book_copies SET barcode = sqlc.narg(barcode), rack = sqlc.narg(rack), price_minor = sqlc.narg(price_minor),
    acquired_on = sqlc.narg(acquired_on), source = sqlc.narg(source), notes = sqlc.narg(notes), status = @status
WHERE tenant_id = @tenant_id AND id = @id;

-- name: LbAccessionTaken :one
SELECT EXISTS (SELECT 1 FROM book_copies WHERE tenant_id = @tenant_id AND upper(accession_no) = upper(@accession_no))::bool;

-- name: LbBarcodeTaken :one
SELECT EXISTS (SELECT 1 FROM book_copies WHERE tenant_id = @tenant_id AND barcode = @barcode
               AND id <> sqlc.narg(except_id)::uuid IS NOT FALSE)::bool;

-- name: LbCopies :many
SELECT c.*, br.name AS branch_name
FROM book_copies c JOIN branches br ON br.id = c.branch_id
WHERE c.tenant_id = @tenant_id AND c.book_id = @book_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR c.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY br.name, c.accession_no;

-- name: LbCopy :one
SELECT c.*, br.name AS branch_name
FROM book_copies c JOIN branches br ON br.id = c.branch_id
WHERE c.tenant_id = @tenant_id AND c.id = @id;

-- name: LbCopyByCode :one
-- A copy by accession number (any case) or barcode, for scanning at the desk.
SELECT c.*, br.name AS branch_name
FROM book_copies c JOIN branches br ON br.id = c.branch_id
JOIN books b ON b.id = c.book_id AND b.deleted_at IS NULL
WHERE c.tenant_id = @tenant_id AND (upper(c.accession_no) = upper(@code) OR c.barcode = @code)
LIMIT 1;

-- name: LbBranchExists :one
SELECT EXISTS (SELECT 1 FROM branches WHERE tenant_id = @tenant_id AND id = @id)::bool;
