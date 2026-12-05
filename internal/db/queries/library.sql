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

-- ── Circulation (4.2, D060) ──

-- name: LbSetting :one
SELECT value FROM settings
WHERE tenant_id = @tenant_id AND key = @key AND (branch_id = sqlc.narg(branch_id) OR branch_id IS NULL)
ORDER BY branch_id NULLS LAST LIMIT 1;

-- name: LbTenantZone :one
SELECT timezone FROM tenants WHERE id = @id;

-- name: LbCopyForUpdate :one
SELECT c.*, b.title, b.authors FROM book_copies c JOIN books b ON b.id = c.book_id AND b.deleted_at IS NULL
WHERE c.tenant_id = @tenant_id AND (c.id = sqlc.narg(id)::uuid OR (sqlc.narg(id)::uuid IS NULL
      AND (upper(c.accession_no) = upper(sqlc.narg(code)::text) OR c.barcode = sqlc.narg(code)::text)))
LIMIT 1
FOR UPDATE OF c;

-- name: LbSetCopyStatus :exec
UPDATE book_copies SET status = @status WHERE tenant_id = @tenant_id AND id = @id;

-- name: LbStudentBorrower :one
SELECT s.id, s.full_name, s.admission_no, s.status, s.branch_id,
       COALESCE((SELECT c.name || COALESCE(' ' || sec.name, '') FROM enrollments e JOIN classes c ON c.id = e.class_id
                 LEFT JOIN sections sec ON sec.id = e.section_id
                 JOIN academic_years y ON y.id = e.academic_year_id AND y.status = 'active'
                 WHERE e.student_id = s.id AND e.status = 'active' ORDER BY y.start_date DESC LIMIT 1), '')::text AS class_name
FROM students s WHERE s.tenant_id = @tenant_id AND s.id = @id AND s.deleted_at IS NULL;

-- name: LbEmployeeBorrower :one
SELECT e.id, e.full_name, e.employee_code, e.status, e.branch_id,
       COALESCE((SELECT d.name FROM designations d WHERE d.id = e.designation_id), '')::text AS designation
FROM employees e WHERE e.tenant_id = @tenant_id AND e.id = @id AND e.deleted_at IS NULL;

-- name: LbBorrowerSearch :many
-- Students and staff matching a name, admission number or employee code (active only), at most 20.
(SELECT 'student'::text AS type, s.id, s.full_name, s.admission_no AS code, s.branch_id,
        COALESCE((SELECT c.name || COALESCE(' ' || sec.name, '') FROM enrollments e JOIN classes c ON c.id = e.class_id
                  LEFT JOIN sections sec ON sec.id = e.section_id
                  JOIN academic_years y ON y.id = e.academic_year_id AND y.status = 'active'
                  WHERE e.student_id = s.id AND e.status = 'active' ORDER BY y.start_date DESC LIMIT 1), '')::text AS detail
 FROM students s
 WHERE s.tenant_id = @tenant_id AND s.deleted_at IS NULL AND s.status = 'active'
   AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR s.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
   AND (s.full_name ILIKE '%' || @q::text || '%' OR upper(s.admission_no) = upper(@q::text))
 ORDER BY s.full_name LIMIT 20)
UNION ALL
(SELECT 'employee'::text, e.id, e.full_name, e.employee_code, e.branch_id,
        COALESCE((SELECT d.name FROM designations d WHERE d.id = e.designation_id), '')::text
 FROM employees e
 WHERE e.tenant_id = @tenant_id AND e.deleted_at IS NULL AND e.status IN ('active','on_leave')
   AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR e.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
   AND (e.full_name ILIKE '%' || @q::text || '%' OR upper(e.employee_code) = upper(@q::text))
 ORDER BY e.full_name LIMIT 20);

-- name: LbOpenCounts :one
-- A borrower's books out and how many are overdue.
SELECT count(*)::int AS open, count(*) FILTER (WHERE due_on < @today)::int AS overdue
FROM book_issues
WHERE tenant_id = @tenant_id AND returned_at IS NULL
  AND (student_id = sqlc.narg(student_id)::uuid OR employee_id = sqlc.narg(employee_id)::uuid);

-- name: LbInsertIssue :exec
INSERT INTO book_issues (id, tenant_id, branch_id, copy_id, book_id, student_id, employee_id, issued_at, due_on, note, issued_by)
VALUES (@id, @tenant_id, @branch_id, @copy_id, @book_id, sqlc.narg(student_id), sqlc.narg(employee_id), @issued_at, @due_on,
        sqlc.narg(note), @issued_by);

-- name: LbIssue :one
SELECT i.*, c.accession_no, c.price_minor, b.title,
       COALESCE(st.full_name, em.full_name, '')::text AS borrower_name,
       COALESCE(st.admission_no, em.employee_code, '')::text AS borrower_code,
       COALESCE(inv.number, '')::text AS fine_invoice_no
FROM book_issues i
JOIN book_copies c ON c.id = i.copy_id
JOIN books b ON b.id = i.book_id
LEFT JOIN students st ON st.id = i.student_id
LEFT JOIN employees em ON em.id = i.employee_id
LEFT JOIN invoices inv ON inv.id = i.fine_invoice_id
WHERE i.tenant_id = @tenant_id AND i.id = @id;

-- name: LbOpenIssueOfCopy :one
SELECT id FROM book_issues WHERE tenant_id = @tenant_id AND copy_id = @copy_id AND returned_at IS NULL;

-- name: LbRenewIssue :exec
UPDATE book_issues SET due_on = @due_on, renewals = renewals + 1 WHERE tenant_id = @tenant_id AND id = @id;

-- name: LbReturnIssue :exec
UPDATE book_issues SET returned_at = @returned_at, return_condition = @return_condition, fine_minor = @fine_minor,
    charge_minor = @charge_minor, fine_status = @fine_status, fine_invoice_id = sqlc.narg(fine_invoice_id),
    returned_by = @returned_by, note = COALESCE(sqlc.narg(note), note)
WHERE tenant_id = @tenant_id AND id = @id AND returned_at IS NULL;

-- name: LbSetFineStatus :exec
UPDATE book_issues SET fine_status = @fine_status WHERE tenant_id = @tenant_id AND id = @id;

-- name: LbIssueList :many
-- Issues newest first. status: open | overdue | returned | fines_due (staff fines awaiting collection).
SELECT i.id, i.branch_id, i.copy_id, i.book_id, i.student_id, i.employee_id, i.issued_at, i.due_on, i.renewals,
       i.returned_at, i.return_condition, i.fine_minor, i.charge_minor, i.fine_status,
       c.accession_no, b.title,
       COALESCE(st.full_name, em.full_name, '')::text AS borrower_name,
       COALESCE(st.admission_no, em.employee_code, '')::text AS borrower_code
FROM book_issues i
JOIN book_copies c ON c.id = i.copy_id
JOIN books b ON b.id = i.book_id
LEFT JOIN students st ON st.id = i.student_id
LEFT JOIN employees em ON em.id = i.employee_id
WHERE i.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR i.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(student_id)::uuid IS NULL OR i.student_id = sqlc.narg(student_id)::uuid)
  AND (sqlc.narg(employee_id)::uuid IS NULL OR i.employee_id = sqlc.narg(employee_id)::uuid)
  AND (sqlc.narg(book_id)::uuid IS NULL OR i.book_id = sqlc.narg(book_id)::uuid)
  AND (sqlc.narg(status)::text IS NULL
       OR (sqlc.narg(status)::text = 'open' AND i.returned_at IS NULL)
       OR (sqlc.narg(status)::text = 'overdue' AND i.returned_at IS NULL AND i.due_on < @today)
       OR (sqlc.narg(status)::text = 'returned' AND i.returned_at IS NOT NULL)
       OR (sqlc.narg(status)::text = 'fines_due' AND i.fine_status = 'due'))
  AND (sqlc.narg(cursor_at)::timestamptz IS NULL OR (i.issued_at, i.id) < (sqlc.narg(cursor_at)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY i.issued_at DESC, i.id DESC
LIMIT @lim;

-- name: LbAvailableCopy :one
-- Whether the branch has a copy of the book on the shelf.
SELECT EXISTS (SELECT 1 FROM book_copies WHERE tenant_id = @tenant_id AND book_id = @book_id AND branch_id = @branch_id
               AND status = 'available')::bool;

-- name: LbHasOpenIssueOfBook :one
SELECT EXISTS (SELECT 1 FROM book_issues WHERE tenant_id = @tenant_id AND book_id = @book_id AND returned_at IS NULL
               AND (student_id = sqlc.narg(student_id)::uuid OR employee_id = sqlc.narg(employee_id)::uuid))::bool;

-- name: LbHasActiveReservation :one
SELECT EXISTS (SELECT 1 FROM book_reservations WHERE tenant_id = @tenant_id AND book_id = @book_id
               AND status IN ('waiting','ready')
               AND (student_id = sqlc.narg(student_id)::uuid OR employee_id = sqlc.narg(employee_id)::uuid))::bool;

-- name: LbWaitingCount :one
SELECT count(*)::int FROM book_reservations
WHERE tenant_id = @tenant_id AND book_id = @book_id AND branch_id = @branch_id AND status = 'waiting';

-- name: LbInsertReservation :exec
INSERT INTO book_reservations (id, tenant_id, branch_id, book_id, student_id, employee_id, created_by)
VALUES (@id, @tenant_id, @branch_id, @book_id, sqlc.narg(student_id), sqlc.narg(employee_id), @created_by);

-- name: LbNextWaiting :one
SELECT id FROM book_reservations
WHERE tenant_id = @tenant_id AND book_id = @book_id AND branch_id = @branch_id AND status = 'waiting'
ORDER BY created_at, id LIMIT 1 FOR UPDATE;

-- name: LbMakeReady :exec
UPDATE book_reservations SET status = 'ready', copy_id = @copy_id, ready_until = @ready_until
WHERE tenant_id = @tenant_id AND id = @id;

-- name: LbReadyForCopy :one
SELECT * FROM book_reservations WHERE tenant_id = @tenant_id AND copy_id = @copy_id AND status = 'ready';

-- name: LbEndReservation :exec
-- fulfilled keeps the copy; cancelled and expired let it go.
UPDATE book_reservations SET status = @status,
    copy_id = CASE WHEN @status::text = 'fulfilled' THEN copy_id ELSE NULL END,
    ready_until = CASE WHEN @status::text = 'fulfilled' THEN ready_until ELSE NULL END
WHERE tenant_id = @tenant_id AND id = @id;

-- name: LbExpiredHolds :many
SELECT id, copy_id, book_id, branch_id FROM book_reservations
WHERE tenant_id = @tenant_id AND status = 'ready' AND ready_until < @today
FOR UPDATE;

-- name: LbReservation :one
SELECT * FROM book_reservations WHERE tenant_id = @tenant_id AND id = @id;

-- name: LbReservationList :many
SELECT r.id, r.branch_id, r.book_id, b.title, r.student_id, r.employee_id, r.status, r.ready_until, r.created_at,
       c.accession_no AS copy_accession_no,
       COALESCE(st.full_name, em.full_name, '')::text AS borrower_name,
       COALESCE(st.admission_no, em.employee_code, '')::text AS borrower_code,
       (SELECT count(*) FROM book_reservations r2 WHERE r2.book_id = r.book_id AND r2.branch_id = r.branch_id
          AND r2.status = 'waiting' AND (r2.created_at, r2.id) <= (r.created_at, r.id))::int AS queue_position
FROM book_reservations r
JOIN books b ON b.id = r.book_id
LEFT JOIN book_copies c ON c.id = r.copy_id
LEFT JOIN students st ON st.id = r.student_id
LEFT JOIN employees em ON em.id = r.employee_id
WHERE r.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR r.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(student_id)::uuid IS NULL OR r.student_id = sqlc.narg(student_id)::uuid)
  AND (sqlc.narg(employee_id)::uuid IS NULL OR r.employee_id = sqlc.narg(employee_id)::uuid)
  AND (CASE WHEN @active::bool THEN r.status IN ('waiting','ready') ELSE true END)
ORDER BY (r.status = 'ready') DESC, r.created_at
LIMIT 200;

-- ── Reports ──

-- name: LbSummary :one
SELECT (SELECT count(*) FROM books b WHERE b.tenant_id = @tenant_id AND b.deleted_at IS NULL)::int AS titles,
       count(*) FILTER (WHERE c.status <> 'withdrawn')::int AS copies,
       count(*) FILTER (WHERE c.status = 'available')::int AS available,
       count(*) FILTER (WHERE c.status = 'issued')::int AS issued,
       count(*) FILTER (WHERE c.status = 'on_hold')::int AS on_hold,
       count(*) FILTER (WHERE c.status = 'lost')::int AS lost,
       count(*) FILTER (WHERE c.status = 'damaged')::int AS damaged,
       (SELECT count(*) FROM book_issues i WHERE i.tenant_id = @tenant_id AND i.returned_at IS NULL AND i.due_on < @today
          AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR i.branch_id = ANY(sqlc.narg(branch_ids)::uuid[])))::int AS overdue,
       (SELECT COALESCE(sum(i.fine_minor + i.charge_minor), 0) FROM book_issues i WHERE i.tenant_id = @tenant_id
          AND i.fine_status = 'due'
          AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR i.branch_id = ANY(sqlc.narg(branch_ids)::uuid[])))::bigint AS fines_due_minor
FROM book_copies c
WHERE c.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR c.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]));

-- name: LbPopular :many
SELECT b.id, b.title, b.authors, count(*)::int AS issues
FROM book_issues i JOIN books b ON b.id = i.book_id
WHERE i.tenant_id = @tenant_id AND i.issued_at >= @from_at AND i.issued_at < @to_at
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR i.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
GROUP BY b.id, b.title, b.authors
ORDER BY count(*) DESC, b.title
LIMIT 20;

-- ── Families ──

-- name: LbGuardianOf :one
SELECT EXISTS (SELECT 1 FROM student_guardians sg JOIN guardians g ON g.id = sg.guardian_id
               JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id AND m.status = 'active'
               WHERE sg.tenant_id = @tenant_id AND sg.student_id = @student_id AND g.user_id = @user_id)::bool;
