-- M07 Fees & Billing.

-- ── Lookups in other modules' tables (read-only, D022) ─────────────────

-- name: FeesYear :one
SELECT branch_id, status, start_date, end_date FROM academic_years WHERE tenant_id = @tenant_id AND id = @id;

-- name: FeesClassBranch :one
SELECT branch_id FROM classes WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: FeesTermCount :one
SELECT count(*)::int FROM terms WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id;

-- ── Fee heads ──────────────────────────────────────────────────────────

-- name: ListFeeHeads :many
SELECT id, name, code, frequency, is_refundable, is_taxable, gl_account_id, sort, created_at, updated_at
FROM fee_heads WHERE tenant_id = @tenant_id AND deleted_at IS NULL
ORDER BY sort, name;

-- name: GetFeeHead :one
SELECT id, name, code, frequency, is_refundable, is_taxable, gl_account_id, sort, created_at, updated_at
FROM fee_heads WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: InsertFeeHead :exec
INSERT INTO fee_heads (id, tenant_id, name, code, frequency, is_refundable, is_taxable, gl_account_id, sort, created_by)
VALUES (@id, @tenant_id, @name, @code, @frequency, @is_refundable, @is_taxable, sqlc.narg(gl_account_id), @sort, @created_by);

-- name: UpdateFeeHead :exec
UPDATE fee_heads
SET name = @name, code = @code, frequency = @frequency, is_refundable = @is_refundable, is_taxable = @is_taxable,
    gl_account_id = sqlc.narg(gl_account_id), sort = @sort, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: DeleteFeeHead :exec
UPDATE fee_heads SET deleted_at = now(), updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- name: FeeHeadInUse :one
SELECT EXISTS (SELECT 1 FROM fee_structure_lines WHERE tenant_id = @tenant_id AND fee_head_id = @id);

-- ── Fee structures ─────────────────────────────────────────────────────

-- name: ListFeeStructures :many
SELECT fs.id, fs.branch_id, fs.academic_year_id, fs.class_id, c.name AS class_name, fs.student_category, fs.name,
       fs.is_active, fs.created_at, fs.updated_at,
       (SELECT count(*) FROM fee_structure_lines l WHERE l.fee_structure_id = fs.id)::int AS line_count
FROM fee_structures fs
JOIN classes c ON c.id = fs.class_id
WHERE fs.tenant_id = @tenant_id
  AND (sqlc.narg(branch_id)::uuid IS NULL OR fs.branch_id = sqlc.narg(branch_id))
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR fs.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR fs.academic_year_id = sqlc.narg(academic_year_id))
  AND (sqlc.narg(class_id)::uuid IS NULL OR fs.class_id = sqlc.narg(class_id))
ORDER BY c.sort, c.name, fs.student_category NULLS FIRST;

-- name: GetFeeStructure :one
SELECT fs.id, fs.branch_id, fs.academic_year_id, fs.class_id, c.name AS class_name, fs.student_category, fs.name,
       fs.is_active, fs.created_at, fs.updated_at
FROM fee_structures fs JOIN classes c ON c.id = fs.class_id
WHERE fs.tenant_id = @tenant_id AND fs.id = @id;

-- name: InsertFeeStructure :exec
INSERT INTO fee_structures (id, tenant_id, branch_id, academic_year_id, class_id, student_category, name, is_active, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @class_id, sqlc.narg(student_category), @name, @is_active, @created_by);

-- name: UpdateFeeStructure :exec
UPDATE fee_structures SET name = @name, student_category = sqlc.narg(student_category), is_active = @is_active, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: DeleteFeeStructure :exec
DELETE FROM fee_structures WHERE tenant_id = @tenant_id AND id = @id;

-- name: ListFeeStructureLines :many
SELECT l.id, l.fee_head_id, h.name AS fee_head_name, h.code AS fee_head_code, l.amount_minor, l.frequency,
       l.applicable_months, l.due_day, l.sort
FROM fee_structure_lines l JOIN fee_heads h ON h.id = l.fee_head_id
WHERE l.tenant_id = @tenant_id AND l.fee_structure_id = @fee_structure_id
ORDER BY l.sort, h.sort, h.name;

-- name: UpsertFeeStructureLine :exec
INSERT INTO fee_structure_lines (id, tenant_id, fee_structure_id, fee_head_id, amount_minor, frequency, applicable_months, due_day, sort)
VALUES (@id, @tenant_id, @fee_structure_id, @fee_head_id, @amount_minor, @frequency, sqlc.narg(applicable_months), sqlc.narg(due_day), @sort)
ON CONFLICT (fee_structure_id, fee_head_id) DO UPDATE
SET amount_minor = EXCLUDED.amount_minor, frequency = EXCLUDED.frequency,
    applicable_months = EXCLUDED.applicable_months, due_day = EXCLUDED.due_day, sort = EXCLUDED.sort;

-- name: DeleteFeeStructureLinesExcept :exec
DELETE FROM fee_structure_lines
WHERE tenant_id = @tenant_id AND fee_structure_id = @fee_structure_id AND NOT (fee_head_id = ANY(@keep_head_ids::uuid[]));

-- name: ActiveFeeHeadIDs :many
SELECT id FROM fee_heads WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]) AND deleted_at IS NULL;

-- ── Installment plans ──────────────────────────────────────────────────

-- name: ListInstallmentPlans :many
SELECT id, fee_structure_id, name, installments, is_default, created_at, updated_at
FROM installment_plans WHERE tenant_id = @tenant_id AND fee_structure_id = @fee_structure_id
ORDER BY is_default DESC, name;

-- name: GetInstallmentPlan :one
SELECT id, fee_structure_id, name, installments, is_default, created_at, updated_at
FROM installment_plans WHERE tenant_id = @tenant_id AND id = @id;

-- name: InsertInstallmentPlan :exec
INSERT INTO installment_plans (id, tenant_id, fee_structure_id, name, installments, is_default, created_by)
VALUES (@id, @tenant_id, @fee_structure_id, @name, @installments, @is_default, @created_by);

-- name: UpdateInstallmentPlan :exec
UPDATE installment_plans SET name = @name, installments = @installments, is_default = @is_default, updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id;

-- name: ClearDefaultInstallmentPlan :exec
UPDATE installment_plans SET is_default = false
WHERE tenant_id = @tenant_id AND fee_structure_id = @fee_structure_id AND is_default AND id <> @keep_id;

-- name: DeleteInstallmentPlan :exec
DELETE FROM installment_plans WHERE tenant_id = @tenant_id AND id = @id;

-- ── Discounts ──────────────────────────────────────────────────────────

-- name: ListDiscountTypes :many
SELECT id, name, code, kind, percent_hundredths, amount_minor, applies_to_fee_head_ids, max_amount_minor, rule,
       rule_config, requires_approval, is_active, created_at, updated_at
FROM discount_types WHERE tenant_id = @tenant_id AND deleted_at IS NULL ORDER BY name;

-- name: GetDiscountType :one
SELECT id, name, code, kind, percent_hundredths, amount_minor, applies_to_fee_head_ids, max_amount_minor, rule,
       rule_config, requires_approval, is_active, created_at, updated_at
FROM discount_types WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: InsertDiscountType :exec
INSERT INTO discount_types (id, tenant_id, name, code, kind, percent_hundredths, amount_minor, applies_to_fee_head_ids,
                            max_amount_minor, rule, rule_config, requires_approval, is_active, created_by)
VALUES (@id, @tenant_id, @name, @code, @kind, sqlc.narg(percent_hundredths), sqlc.narg(amount_minor), sqlc.narg(applies_to_fee_head_ids),
        sqlc.narg(max_amount_minor), @rule, @rule_config, @requires_approval, @is_active, @created_by);

-- name: UpdateDiscountType :exec
UPDATE discount_types
SET name = @name, code = @code, kind = @kind, percent_hundredths = sqlc.narg(percent_hundredths), amount_minor = sqlc.narg(amount_minor),
    applies_to_fee_head_ids = sqlc.narg(applies_to_fee_head_ids), max_amount_minor = sqlc.narg(max_amount_minor),
    rule = @rule, rule_config = @rule_config, requires_approval = @requires_approval, is_active = @is_active,
    updated_by = @updated_by
WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: DeleteDiscountType :exec
UPDATE discount_types SET deleted_at = now(), is_active = false, updated_by = @updated_by WHERE tenant_id = @tenant_id AND id = @id;

-- name: DiscountTypeInUse :one
SELECT EXISTS (SELECT 1 FROM student_discounts WHERE tenant_id = @tenant_id AND discount_type_id = @id AND status IN ('pending','approved'));

-- name: FeesStudent :one
SELECT branch_id, status, full_name, admission_no FROM students WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: ListStudentDiscounts :many
SELECT sd.id, sd.student_id, s.full_name AS student_name, s.admission_no, s.branch_id, sd.discount_type_id,
       dt.name AS discount_name, dt.kind, sd.academic_year_id, sd.percent_hundredths, sd.amount_minor,
       dt.percent_hundredths AS type_percent_hundredths, dt.amount_minor AS type_amount_minor,
       sd.valid_from, sd.valid_to, sd.reason, sd.status, sd.requested_by, sd.decided_by, sd.decided_at, sd.decision_note,
       sd.created_at
FROM student_discounts sd
JOIN students s ON s.id = sd.student_id
JOIN discount_types dt ON dt.id = sd.discount_type_id
WHERE sd.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR s.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(student_id)::uuid IS NULL OR sd.student_id = sqlc.narg(student_id))
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR sd.academic_year_id = sqlc.narg(academic_year_id))
  AND (sqlc.narg(status)::text IS NULL OR sd.status = sqlc.narg(status))
  AND (sqlc.narg(only_id)::uuid IS NULL OR sd.id = sqlc.narg(only_id))
ORDER BY sd.created_at DESC
LIMIT 200;

-- name: InsertStudentDiscount :exec
INSERT INTO student_discounts (id, tenant_id, student_id, discount_type_id, academic_year_id, percent_hundredths, amount_minor,
                               valid_from, valid_to, reason, status, requested_by, decided_by, decided_at)
VALUES (@id, @tenant_id, @student_id, @discount_type_id, @academic_year_id, sqlc.narg(percent_hundredths), sqlc.narg(amount_minor),
        @valid_from, sqlc.narg(valid_to), @reason, @status, @requested_by, sqlc.narg(decided_by), sqlc.narg(decided_at));

-- name: DecideStudentDiscount :execrows
UPDATE student_discounts
SET status = @to_status, decided_by = @decided_by, decided_at = @decided_at, decision_note = sqlc.narg(decision_note)
WHERE tenant_id = @tenant_id AND id = @id AND status = @from_status;

-- ── Invoicing inputs ───────────────────────────────────────────────────

-- name: FeesSetting :one
-- A setting's value for a branch (branch override first, then tenant-wide).
SELECT value FROM settings
WHERE tenant_id = @tenant_id AND key = @key AND (branch_id = sqlc.narg(branch_id) OR branch_id IS NULL)
ORDER BY branch_id NULLS LAST LIMIT 1;

-- name: FeesTermStarts :many
SELECT start_date FROM terms WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id ORDER BY start_date;

-- name: BillableEnrollments :many
SELECT e.id, e.student_id, e.class_id, e.section_id, s.category, s.full_name, s.admission_no
FROM enrollments e JOIN students s ON s.id = e.student_id
WHERE e.tenant_id = @tenant_id AND e.academic_year_id = @academic_year_id AND e.status = 'active'
  AND s.branch_id = @branch_id AND s.status = 'active' AND s.deleted_at IS NULL
  AND (sqlc.narg(class_ids)::uuid[] IS NULL OR e.class_id = ANY(sqlc.narg(class_ids)::uuid[]))
  AND (sqlc.narg(section_ids)::uuid[] IS NULL OR e.section_id = ANY(sqlc.narg(section_ids)::uuid[]))
  AND (sqlc.narg(student_id)::uuid IS NULL OR e.student_id = sqlc.narg(student_id))
ORDER BY e.class_id, e.section_id, s.full_name, s.id;

-- name: StructureFor :one
-- The student's category structure if there is one, else the class default.
SELECT id FROM fee_structures
WHERE tenant_id = @tenant_id AND academic_year_id = @academic_year_id AND class_id = @class_id AND is_active
  AND (student_category IS NULL OR student_category = sqlc.narg(category))
ORDER BY student_category NULLS LAST LIMIT 1;

-- name: DefaultInstallmentPlan :one
SELECT installments FROM installment_plans WHERE tenant_id = @tenant_id AND fee_structure_id = @fee_structure_id AND is_default;

-- name: BilledHeads :many
-- Fee heads already billed to a student (in a year, or ever when the year is NULL) on live invoices.
SELECT DISTINCT l.fee_head_id
FROM invoice_lines l JOIN invoices i ON i.id = l.invoice_id
WHERE i.tenant_id = @tenant_id AND i.student_id = @student_id AND i.status <> 'void'
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR i.academic_year_id = sqlc.narg(academic_year_id));

-- name: StudentGrantedDiscounts :many
SELECT dt.id, dt.name, dt.kind, COALESCE(sd.percent_hundredths, dt.percent_hundredths) AS percent_hundredths,
       COALESCE(sd.amount_minor, dt.amount_minor) AS amount_minor, dt.applies_to_fee_head_ids, dt.max_amount_minor
FROM student_discounts sd JOIN discount_types dt ON dt.id = sd.discount_type_id
WHERE sd.tenant_id = @tenant_id AND sd.student_id = @student_id AND sd.academic_year_id = @academic_year_id
  AND sd.status = 'approved' AND sd.valid_from <= @on_date AND (sd.valid_to IS NULL OR sd.valid_to >= @on_date)
  AND dt.is_active
ORDER BY sd.created_at;

-- name: RuleDiscountTypes :many
SELECT id, name, kind, percent_hundredths, amount_minor, applies_to_fee_head_ids, max_amount_minor, rule, rule_config
FROM discount_types
WHERE tenant_id = @tenant_id AND rule IN ('sibling','staff_child','category') AND is_active AND deleted_at IS NULL
ORDER BY name;

-- name: SiblingOrder :many
-- The student and their active siblings (sharing any guardian), eldest admission first.
SELECT s.id FROM students s
WHERE s.tenant_id = @tenant_id AND s.deleted_at IS NULL AND s.status = 'active'
  AND EXISTS (SELECT 1 FROM student_guardians sg
              WHERE sg.student_id = s.id
                AND sg.guardian_id IN (SELECT g.guardian_id FROM student_guardians g WHERE g.student_id = @student_id))
ORDER BY s.admission_date, s.id;

-- name: IsStaffChild :one
SELECT EXISTS (
    SELECT 1 FROM student_guardians sg
    JOIN guardians g ON g.id = sg.guardian_id
    JOIN employees emp ON emp.user_id = g.user_id AND emp.tenant_id = g.tenant_id
    WHERE sg.tenant_id = @tenant_id AND sg.student_id = @student_id AND g.user_id IS NOT NULL
      AND emp.status IN ('active','on_leave') AND emp.deleted_at IS NULL);

-- ── Batches ────────────────────────────────────────────────────────────

-- name: InsertInvoiceBatch :exec
INSERT INTO invoice_batches (id, tenant_id, branch_id, academic_year_id, kind, period_label, month, installment_seq,
                             issue_date, due_date, scope, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @kind, @period_label, sqlc.narg(month), sqlc.narg(installment_seq),
        @issue_date, sqlc.narg(due_date), @scope, @created_by);

-- name: GetInvoiceBatch :one
SELECT id, branch_id, academic_year_id, kind, period_label, month, installment_seq, issue_date, due_date, scope, status,
       total_invoices, total_net_minor, skipped, error, created_by, created_at, finished_at
FROM invoice_batches WHERE tenant_id = @tenant_id AND id = @id;

-- name: ListInvoiceBatches :many
SELECT id, branch_id, academic_year_id, kind, period_label, month, installment_seq, issue_date, due_date, scope, status,
       total_invoices, total_net_minor, skipped, error, created_by, created_at, finished_at
FROM invoice_batches
WHERE tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
ORDER BY created_at DESC LIMIT 50;

-- name: StartInvoiceBatch :execrows
UPDATE invoice_batches SET status = 'running' WHERE tenant_id = @tenant_id AND id = @id AND status IN ('queued','running');

-- name: FinishInvoiceBatch :exec
UPDATE invoice_batches
SET status = @status, total_invoices = @total_invoices, total_net_minor = @total_net_minor, skipped = @skipped,
    error = sqlc.narg(error), finished_at = @finished_at
WHERE tenant_id = @tenant_id AND id = @id;

-- ── Invoices ───────────────────────────────────────────────────────────

-- name: LiveInvoiceExists :one
SELECT EXISTS (SELECT 1 FROM invoices WHERE tenant_id = @tenant_id AND student_id = @student_id
               AND academic_year_id = @academic_year_id AND period_label = @period_label AND status <> 'void');

-- name: InsertInvoice :exec
INSERT INTO invoices (id, tenant_id, branch_id, academic_year_id, student_id, enrollment_id, fee_structure_id, batch_id,
                      number, period_label, issue_date, due_date, gross_minor, discount_minor, fine_minor, net_minor,
                      status, created_by)
VALUES (@id, @tenant_id, @branch_id, @academic_year_id, @student_id, @enrollment_id, sqlc.narg(fee_structure_id), sqlc.narg(batch_id),
        @number, @period_label, @issue_date, @due_date, @gross_minor, @discount_minor, 0, @net_minor, 'issued', @created_by);

-- name: InsertInvoiceLine :exec
INSERT INTO invoice_lines (id, tenant_id, invoice_id, fee_head_id, description, gross_minor, discount_minor, net_minor,
                           discount_breakdown, sort)
VALUES (@id, @tenant_id, @invoice_id, @fee_head_id, @description, @gross_minor, @discount_minor, @net_minor,
        @discount_breakdown, @sort);

-- name: ListInvoices :many
SELECT i.id, i.branch_id, i.academic_year_id, i.student_id, s.full_name AS student_name, s.admission_no, i.batch_id,
       i.number, i.period_label, i.issue_date, i.due_date, i.gross_minor, i.discount_minor, i.fine_minor, i.net_minor,
       i.paid_minor, i.balance_minor, i.status, i.created_at
FROM invoices i JOIN students s ON s.id = i.student_id
WHERE i.tenant_id = @tenant_id
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR i.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(branch_id)::uuid IS NULL OR i.branch_id = sqlc.narg(branch_id))
  AND (sqlc.narg(student_id)::uuid IS NULL OR i.student_id = sqlc.narg(student_id))
  AND (sqlc.narg(batch_id)::uuid IS NULL OR i.batch_id = sqlc.narg(batch_id))
  AND (sqlc.narg(academic_year_id)::uuid IS NULL OR i.academic_year_id = sqlc.narg(academic_year_id))
  AND (sqlc.narg(period_label)::text IS NULL OR i.period_label = sqlc.narg(period_label))
  AND (sqlc.narg(status)::text IS NULL OR i.status = sqlc.narg(status))
  AND (sqlc.narg(q)::text IS NULL OR i.number ILIKE sqlc.narg(q) || '%' OR s.full_name ILIKE '%' || sqlc.narg(q) || '%'
       OR s.admission_no ILIKE sqlc.narg(q) || '%')
  AND (sqlc.narg(overdue_on)::date IS NULL
       OR (i.status IN ('issued', 'partially_paid') AND i.balance_minor > 0 AND i.due_date < sqlc.narg(overdue_on)::date))
  AND (sqlc.narg(class_id)::uuid IS NULL OR sqlc.narg(section_id)::uuid IS NOT NULL OR EXISTS (
       SELECT 1 FROM enrollments e WHERE e.id = i.enrollment_id AND e.class_id = sqlc.narg(class_id)::uuid))
  AND (sqlc.narg(section_id)::uuid IS NULL OR EXISTS (
       SELECT 1 FROM enrollments e WHERE e.id = i.enrollment_id AND e.section_id = sqlc.narg(section_id)::uuid))
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL OR (i.created_at, i.id) < (sqlc.narg(cursor_ts)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY i.created_at DESC, i.id DESC
LIMIT @lim;

-- name: GetInvoice :one
SELECT i.id, i.branch_id, i.academic_year_id, i.student_id, s.full_name AS student_name, s.admission_no, i.enrollment_id,
       i.fee_structure_id, i.batch_id, i.number, i.period_label, i.issue_date, i.due_date, i.gross_minor, i.discount_minor,
       i.fine_minor, i.net_minor, i.paid_minor, i.balance_minor, i.status, i.voided_reason, i.voided_by, i.voided_at,
       i.created_at
FROM invoices i JOIN students s ON s.id = i.student_id
WHERE i.tenant_id = @tenant_id AND i.id = @id;

-- name: ListInvoiceLines :many
SELECT l.id, l.fee_head_id, h.code AS fee_head_code, l.description, l.gross_minor, l.discount_minor, l.net_minor,
       l.discount_breakdown
FROM invoice_lines l JOIN fee_heads h ON h.id = l.fee_head_id
WHERE l.tenant_id = @tenant_id AND l.invoice_id = @invoice_id ORDER BY l.sort;

-- name: VoidInvoice :execrows
UPDATE invoices SET status = 'void', voided_reason = @reason, voided_by = @voided_by, voided_at = @voided_at,
                    version = version + 1
WHERE tenant_id = @tenant_id AND id = @id AND status IN ('issued','overdue') AND paid_minor = 0;

-- name: BatchTotals :one
SELECT count(*)::int AS invoices, COALESCE(sum(net_minor), 0)::bigint AS net_minor
FROM invoices WHERE tenant_id = @tenant_id AND batch_id = @batch_id AND status <> 'void';

-- name: FeesTenantTimezone :one
SELECT timezone FROM tenants WHERE id = @tenant_id;

-- name: FeesCurrentEnrollment :one
-- The student's active enrollment in an active (open) year, for one-off charges (D060).
SELECT e.id, e.academic_year_id, c.branch_id
FROM enrollments e
JOIN classes c ON c.id = e.class_id
JOIN academic_years y ON y.id = e.academic_year_id AND y.status = 'active'
WHERE e.tenant_id = @tenant_id AND e.student_id = @student_id AND e.status = 'active'
ORDER BY y.start_date DESC LIMIT 1;

-- name: FeesHeadByCode :one
SELECT id FROM fee_heads WHERE tenant_id = @tenant_id AND code = @code AND deleted_at IS NULL;

-- name: FeesTransportSpans :many
-- The student's transport rides in the year with the stop's monthly fee (D062), for the TRANSPORT invoice line.
SELECT a.from_date, COALESCE(a.to_date, y.end_date)::date AS to_date, st.fee_minor, r.name AS route_name, st.name AS stop_name
FROM student_transport a
JOIN route_stops st ON st.id = a.route_stop_id
JOIN transport_routes r ON r.id = a.route_id
JOIN academic_years y ON y.id = a.academic_year_id
WHERE a.tenant_id = @tenant_id AND a.student_id = @student_id AND a.academic_year_id = @academic_year_id
ORDER BY a.from_date;

-- name: FeesHostelSpans :many
-- The student's hostel stays in the year with the room's monthly fee (D070), for the HOSTEL invoice line.
SELECT a.from_date, COALESCE(a.to_date, y.end_date)::date AS to_date, r.fee_minor, h.name AS hostel_name, r.room_no
FROM hostel_allocations a
JOIN hostel_rooms r ON r.id = a.room_id
JOIN hostels h ON h.id = a.hostel_id
JOIN academic_years y ON y.id = a.academic_year_id
WHERE a.tenant_id = @tenant_id AND a.student_id = @student_id AND a.academic_year_id = @academic_year_id
ORDER BY a.from_date;

-- ── Families ──

-- name: FeesGuardianOf :one
SELECT EXISTS (SELECT 1 FROM student_guardians sg JOIN guardians g ON g.id = sg.guardian_id
               JOIN tenant_memberships m ON m.tenant_id = g.tenant_id AND m.user_id = g.user_id AND m.status = 'active'
               WHERE sg.tenant_id = @tenant_id AND sg.student_id = @student_id AND g.user_id = @user_id)::bool;
