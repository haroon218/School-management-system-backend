-- M07 payments, credits, fines and ledgers (fees module).

-- name: OpenInvoicesForUpdate :many
-- The student's unpaid invoices, oldest due first (FIFO allocation order), locked for the payment.
SELECT id, number, due_date, net_minor, paid_minor, status
FROM invoices
WHERE tenant_id = @tenant_id AND student_id = @student_id AND status IN ('issued','partially_paid','overdue')
  AND net_minor > paid_minor
ORDER BY due_date, issue_date, number
FOR UPDATE;

-- name: AddInvoicePaid :exec
UPDATE invoices
SET paid_minor = paid_minor + @delta,
    status = CASE WHEN paid_minor + @delta = net_minor THEN 'paid'
                  WHEN paid_minor + @delta = 0 THEN 'issued' ELSE 'partially_paid' END,
    version = version + 1
WHERE tenant_id = @tenant_id AND id = @id;

-- name: PaymentByIdempotencyKey :one
SELECT id FROM payments WHERE tenant_id = @tenant_id AND idempotency_key = @idempotency_key;

-- name: GuardianOfStudent :one
SELECT EXISTS (SELECT 1 FROM student_guardians WHERE tenant_id = @tenant_id AND student_id = @student_id AND guardian_id = @guardian_id);

-- name: InsertPayment :exec
INSERT INTO payments (id, tenant_id, branch_id, student_id, payer_guardian_id, receipt_no, amount_minor, mode, reference,
                      paid_at, received_by, idempotency_key, notes)
VALUES (@id, @tenant_id, @branch_id, @student_id, sqlc.narg(payer_guardian_id), @receipt_no, @amount_minor, @mode,
        sqlc.narg(reference), @paid_at, @received_by, sqlc.narg(idempotency_key), sqlc.narg(notes));

-- name: InsertPaymentAllocation :exec
INSERT INTO payment_allocations (id, tenant_id, payment_id, invoice_id, amount_minor)
VALUES (@id, @tenant_id, @payment_id, @invoice_id, @amount_minor);

-- name: GetPayment :one
SELECT p.id, p.branch_id, p.student_id, s.full_name AS student_name, s.admission_no, p.payer_guardian_id,
       g.full_name AS payer_name, p.receipt_no, p.amount_minor, p.mode, p.reference, p.paid_at, p.received_by,
       p.status, p.notes, p.reversed_reason, p.reversed_by, p.reversed_at, p.created_at,
       COALESCE((SELECT sc.amount_minor FROM student_credits sc WHERE sc.payment_id = p.id), 0)::bigint AS credit_minor
FROM payments p
JOIN students s ON s.id = p.student_id
LEFT JOIN guardians g ON g.id = p.payer_guardian_id
WHERE p.tenant_id = @tenant_id AND p.id = @id;

-- name: ListPayments :many
SELECT p.id, p.branch_id, p.student_id, s.full_name AS student_name, s.admission_no, p.receipt_no, p.amount_minor,
       p.mode, p.reference, p.paid_at, p.status, p.created_at
FROM payments p JOIN students s ON s.id = p.student_id
WHERE p.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR p.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR p.branch_id = sqlc.narg(branch_id))
  AND (sqlc.narg(student_id)::uuid IS NULL OR p.student_id = sqlc.narg(student_id))
  AND (sqlc.narg(invoice_id)::uuid IS NULL OR EXISTS (
       SELECT 1 FROM payment_allocations pa WHERE pa.payment_id = p.id AND pa.invoice_id = sqlc.narg(invoice_id)::uuid))
  AND (sqlc.narg(mode)::text IS NULL OR p.mode = sqlc.narg(mode))
  AND (sqlc.narg(status)::text IS NULL OR p.status = sqlc.narg(status))
  AND (sqlc.narg(from_ts)::timestamptz IS NULL OR p.paid_at >= sqlc.narg(from_ts))
  AND (sqlc.narg(to_ts)::timestamptz IS NULL OR p.paid_at < sqlc.narg(to_ts))
  AND (sqlc.narg(q)::text IS NULL OR p.receipt_no ILIKE sqlc.narg(q) || '%' OR s.full_name ILIKE '%' || sqlc.narg(q) || '%'
       OR s.admission_no ILIKE sqlc.narg(q) || '%')
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL OR (p.paid_at, p.id) < (sqlc.narg(cursor_ts)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY p.paid_at DESC, p.id DESC
LIMIT @lim;

-- name: ListPaymentAllocations :many
SELECT a.invoice_id, i.number, i.period_label, a.amount_minor
FROM payment_allocations a JOIN invoices i ON i.id = a.invoice_id
WHERE a.tenant_id = @tenant_id AND a.payment_id = @payment_id
ORDER BY a.created_at, a.id;

-- name: ReversePayment :execrows
UPDATE payments SET status = 'reversed', reversed_reason = @reason, reversed_by = @reversed_by, reversed_at = @reversed_at
WHERE tenant_id = @tenant_id AND id = @id AND status = 'completed';

-- name: LockInvoices :exec
SELECT id FROM invoices WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]) ORDER BY id FOR UPDATE;

-- ── Credits ──────────────────────────────────────────────────────────────

-- name: InsertStudentCredit :exec
INSERT INTO student_credits (id, tenant_id, student_id, source, amount_minor, remaining_minor, payment_id)
VALUES (@id, @tenant_id, @student_id, @source, @amount_minor, @amount_minor, sqlc.narg(payment_id));

-- name: PaymentCreditForUpdate :one
SELECT id, amount_minor, remaining_minor FROM student_credits
WHERE tenant_id = @tenant_id AND payment_id = @payment_id FOR UPDATE;

-- name: AvailableCreditsForUpdate :many
SELECT id, remaining_minor FROM student_credits
WHERE tenant_id = @tenant_id AND student_id = @student_id AND remaining_minor > 0
ORDER BY created_at, id
FOR UPDATE;

-- name: UseCredit :exec
UPDATE student_credits SET remaining_minor = remaining_minor - @amount WHERE tenant_id = @tenant_id AND id = @id;

-- name: InsertCreditApplication :exec
INSERT INTO credit_applications (id, tenant_id, credit_id, invoice_id, amount_minor)
VALUES (@id, @tenant_id, @credit_id, @invoice_id, @amount_minor);

-- name: StudentCreditBalance :one
SELECT COALESCE(sum(remaining_minor), 0)::bigint FROM student_credits WHERE tenant_id = @tenant_id AND student_id = @student_id;

-- ── Fines ────────────────────────────────────────────────────────────────

-- name: OverdueInvoicesForUpdate :many
SELECT i.id, i.branch_id, i.due_date, i.net_minor, i.fine_minor,
       COALESCE((SELECT sum(f.amount_minor) FROM invoice_fines f WHERE f.invoice_id = i.id AND f.kind = 'late_fee'), 0)::bigint AS charged_minor
FROM invoices i
WHERE i.tenant_id = @tenant_id AND i.status IN ('issued','partially_paid','overdue') AND i.net_minor > i.paid_minor
  AND i.due_date < @before
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR i.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR i.branch_id = sqlc.narg(branch_id))
ORDER BY i.id
FOR UPDATE OF i;

-- name: InsertInvoiceFine :exec
INSERT INTO invoice_fines (id, tenant_id, invoice_id, kind, amount_minor, reason, created_by)
VALUES (@id, @tenant_id, @invoice_id, @kind, @amount_minor, sqlc.narg(reason), sqlc.narg(created_by));

-- name: AddInvoiceFine :exec
-- delta may be negative (waiver); paid-up invoices become paid when a waiver closes the balance.
UPDATE invoices
SET fine_minor = fine_minor + @delta, net_minor = net_minor + @delta,
    status = CASE WHEN paid_minor > 0 AND paid_minor = net_minor + @delta THEN 'paid' ELSE status END,
    version = version + 1
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ListInvoiceFines :many
SELECT id, kind, amount_minor, reason, created_by, created_at FROM invoice_fines
WHERE tenant_id = @tenant_id AND invoice_id = @invoice_id ORDER BY created_at, id;

-- ── Ledger ───────────────────────────────────────────────────────────────

-- name: LedgerEntries :many
-- Debits (+) and credits (−) for students, oldest first: invoices (and their voiding), payments (and their reversal).
SELECT * FROM (
    SELECT i.student_id, i.issue_date::timestamptz AS at, 'invoice' AS kind, i.id AS ref_id, i.number AS ref,
           i.period_label AS detail, i.net_minor AS amount_minor, i.created_at AS seq
    FROM invoices i WHERE i.tenant_id = @tenant_id AND i.student_id = ANY(@student_ids::uuid[])
    UNION ALL
    SELECT i.student_id, COALESCE(i.voided_at, i.created_at), 'invoice_void', i.id, i.number, COALESCE(i.voided_reason, ''), -i.net_minor, COALESCE(i.voided_at, i.created_at)
    FROM invoices i WHERE i.tenant_id = @tenant_id AND i.student_id = ANY(@student_ids::uuid[]) AND i.status = 'void'
    UNION ALL
    SELECT p.student_id, p.paid_at, 'payment', p.id, p.receipt_no, p.mode, -p.amount_minor, p.created_at
    FROM payments p WHERE p.tenant_id = @tenant_id AND p.student_id = ANY(@student_ids::uuid[])
    UNION ALL
    SELECT p.student_id, COALESCE(p.reversed_at, p.paid_at), 'payment_reversal', p.id, p.receipt_no, COALESCE(p.reversed_reason, ''), p.amount_minor, COALESCE(p.reversed_at, p.paid_at)
    FROM payments p WHERE p.tenant_id = @tenant_id AND p.student_id = ANY(@student_ids::uuid[]) AND p.status = 'reversed'
) e
ORDER BY e.at, e.seq, e.ref_id;

-- name: FamilyStudents :many
SELECT s.id, s.full_name, s.admission_no, s.branch_id
FROM student_guardians sg JOIN students s ON s.id = sg.student_id
WHERE sg.tenant_id = @tenant_id AND sg.guardian_id = @guardian_id AND s.deleted_at IS NULL
ORDER BY s.admission_date, s.id;

-- name: ListDefaulters :many
-- Students with overdue balances on @today, longest overdue first (keyset on oldest due date, student id).
-- class/section filter the overdue invoices' enrollments; the student's class/section come from the newest of them.
WITH d AS (
    SELECT i.student_id, sum(i.balance_minor)::bigint AS overdue_minor, min(i.due_date)::date AS oldest_due_date,
           count(*)::int AS invoices,
           (array_agg(i.enrollment_id ORDER BY i.due_date DESC, i.id DESC))[1] AS enrollment_id
    FROM invoices i
    WHERE i.tenant_id = @tenant_id AND i.status IN ('issued', 'partially_paid') AND i.balance_minor > 0
      AND i.due_date < @today::date
      AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR i.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
      AND (sqlc.narg(branch_id)::uuid IS NULL OR i.branch_id = sqlc.narg(branch_id))
      AND (sqlc.narg(academic_year_id)::uuid IS NULL OR i.academic_year_id = sqlc.narg(academic_year_id))
      AND (sqlc.narg(class_id)::uuid IS NULL OR EXISTS (
           SELECT 1 FROM enrollments e WHERE e.id = i.enrollment_id AND e.class_id = sqlc.narg(class_id)::uuid))
      AND (sqlc.narg(section_id)::uuid IS NULL OR EXISTS (
           SELECT 1 FROM enrollments e WHERE e.id = i.enrollment_id AND e.section_id = sqlc.narg(section_id)::uuid))
    GROUP BY i.student_id
)
SELECT s.id, s.full_name, s.admission_no, s.branch_id, d.overdue_minor, d.oldest_due_date, d.invoices,
       c.name AS class_name, sec.name AS section_name,
       COALESCE(g.full_name, '')::text AS guardian_name, COALESCE(g.phone, '')::text AS guardian_phone,
       count(*) OVER ()::bigint AS total
FROM d
JOIN students s ON s.id = d.student_id
LEFT JOIN enrollments e ON e.id = d.enrollment_id
LEFT JOIN classes c ON c.id = e.class_id
LEFT JOIN sections sec ON sec.id = e.section_id
LEFT JOIN LATERAL (
    SELECT gu.full_name, gu.phone FROM student_guardians sg JOIN guardians gu ON gu.id = sg.guardian_id
    WHERE sg.student_id = s.id
    ORDER BY sg.is_fee_payer DESC, sg.is_primary_contact DESC, sg.created_at
    LIMIT 1
) g ON true
WHERE d.oldest_due_date <= sqlc.arg(today)::date - sqlc.arg(min_days)::int
  AND (sqlc.narg(q)::text IS NULL OR s.full_name ILIKE '%' || sqlc.narg(q) || '%' OR s.admission_no ILIKE sqlc.narg(q) || '%')
  AND (sqlc.narg(cursor_due)::date IS NULL OR (d.oldest_due_date, s.id) > (sqlc.narg(cursor_due)::date, sqlc.narg(cursor_id)::uuid))
ORDER BY d.oldest_due_date, s.id
LIMIT @lim;

-- name: FeesReminderTargets :many
-- Students with an open balance on invoices due in [@due_from, @due_to], one row each (at most 5000).
SELECT i.student_id, s.full_name, sum(i.balance_minor)::bigint AS balance_minor, min(i.due_date)::date AS oldest_due_date,
       count(*)::int AS invoices, string_agg(i.number, ', ' ORDER BY i.due_date, i.number)::text AS numbers
FROM invoices i
JOIN students s ON s.id = i.student_id
WHERE i.tenant_id = @tenant_id AND i.status IN ('issued', 'partially_paid') AND i.balance_minor > 0
  AND i.due_date BETWEEN @due_from::date AND @due_to::date
  AND s.status = 'active'
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR i.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR i.branch_id = sqlc.narg(branch_id))
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR i.academic_year_id = sqlc.narg(academic_year_id))
  AND (sqlc.narg(class_id)::uuid IS NULL OR EXISTS (
       SELECT 1 FROM enrollments e WHERE e.id = i.enrollment_id AND e.class_id = sqlc.narg(class_id)::uuid))
  AND (sqlc.narg(section_id)::uuid IS NULL OR EXISTS (
       SELECT 1 FROM enrollments e WHERE e.id = i.enrollment_id AND e.section_id = sqlc.narg(section_id)::uuid))
  AND (sqlc.narg(student_ids)::uuid[] IS NULL OR i.student_id = ANY(sqlc.narg(student_ids)::uuid[]))
GROUP BY i.student_id, s.full_name
ORDER BY min(i.due_date), i.student_id
LIMIT 5000;

-- name: FeesTenantCurrency :one
SELECT currency FROM tenants WHERE id = @tenant_id;

-- name: OverdueByStudent :many
-- Overdue balance per student on @today (E4 admit card hold).
SELECT i.student_id, sum(i.balance_minor)::bigint AS overdue_minor
FROM invoices i
WHERE i.tenant_id = @tenant_id AND i.student_id = ANY(@student_ids::uuid[])
  AND i.status IN ('issued', 'partially_paid') AND i.balance_minor > 0 AND i.due_date < @today::date
GROUP BY i.student_id;
