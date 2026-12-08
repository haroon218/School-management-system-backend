-- Recheck requests (E9, D102).

-- name: RqSetWindow :exec
UPDATE exams SET recheck_until = sqlc.narg(recheck_until), recheck_fee_minor = @fee_minor, updated_by = @user_id
WHERE tenant_id = @tenant_id AND id = @id;

-- name: RqResult :one
-- An exam result with what a recheck needs: the exam's window and fee, and the student.
SELECT r.id, x.id AS exam_id, x.branch_id, x.name AS exam_name, x.status AS exam_status,
       COALESCE(to_char(x.recheck_until, 'YYYY-MM-DD'), '')::text AS recheck_until, x.recheck_fee_minor,
       r.enrollment_id, COALESCE(r.section_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS section_id,
       en.student_id, st.full_name AS student_name, (r.published_at IS NOT NULL)::bool AS published,
       y.status AS year_status
FROM results r
JOIN exams x ON x.id = r.exam_id
JOIN academic_years y ON y.id = x.academic_year_id
JOIN enrollments en ON en.id = r.enrollment_id
JOIN students st ON st.id = en.student_id
WHERE r.tenant_id = @tenant_id AND r.id = @id;

-- name: RqResultPapers :many
-- The papers of a result's exam for its class with the student's mark on each.
SELECT p.id AS paper_id, sj.name AS subject_name, sj.assessment_mode, (p.max_marks * 100)::bigint AS max_x100,
       COALESCE((m.marks_obtained * 100)::bigint, -1)::bigint AS marks_x100, COALESCE(m.grade, '')::text AS grade,
       (m.id IS NOT NULL AND NOT m.is_absent AND NOT m.is_exempt
        AND (m.marks_obtained IS NOT NULL OR m.grade IS NOT NULL))::bool AS sat
FROM results r
JOIN exam_papers p ON p.exam_id = r.exam_id AND p.class_id = r.class_id
JOIN subjects sj ON sj.id = p.subject_id
LEFT JOIN marks m ON m.exam_paper_id = p.id AND m.enrollment_id = r.enrollment_id
WHERE r.tenant_id = @tenant_id AND r.id = @result_id
ORDER BY sj.name;

-- name: RqList :many
SELECT rr.id, rr.branch_id, rr.exam_id, x.name AS exam_name, rr.result_id, rr.exam_paper_id, sj.name AS subject_name,
       sj.assessment_mode, (p.max_marks * 100)::bigint AS max_x100, rr.enrollment_id, st.id AS student_id,
       st.full_name, st.admission_no, COALESCE(en.roll_no, '')::text AS roll_no, c.name AS class_name,
       s.name AS section_name, rr.section_id, rr.reason, rr.status,
       COALESCE((rr.marks_before * 100)::bigint, -1)::bigint AS before_x100, COALESCE(rr.grade_before, '')::text AS grade_before,
       COALESCE((rr.marks_after * 100)::bigint, -1)::bigint AS after_x100, COALESCE(rr.grade_after, '')::text AS grade_after,
       rr.outcome_note, COALESCE(rv.full_name, '')::text AS reviewed_by_name, rr.reviewed_at, rr.fee_minor, rr.invoice_no,
       COALESCE(rq.full_name, '')::text AS requested_by_name, rr.created_at,
       EXISTS (SELECT 1 FROM teacher_assignments ta JOIN employees e ON e.id = ta.employee_id
               WHERE ta.tenant_id = rr.tenant_id AND ta.section_id = rr.section_id AND ta.subject_id = p.subject_id
                 AND e.user_id = @user_id AND e.deleted_at IS NULL)::bool AS mine
FROM recheck_requests rr
JOIN exams x ON x.id = rr.exam_id
JOIN exam_papers p ON p.id = rr.exam_paper_id
JOIN subjects sj ON sj.id = p.subject_id
JOIN enrollments en ON en.id = rr.enrollment_id
JOIN students st ON st.id = en.student_id
JOIN sections s ON s.id = rr.section_id
JOIN classes c ON c.id = s.class_id
LEFT JOIN users rv ON rv.id = rr.reviewed_by
LEFT JOIN users rq ON rq.id = rr.requested_by
WHERE rr.tenant_id = @tenant_id
  AND (sqlc.narg(branch_id)::uuid IS NULL OR rr.branch_id = sqlc.narg(branch_id))
  AND (sqlc.narg(exam_id)::uuid IS NULL OR rr.exam_id = sqlc.narg(exam_id))
  AND (sqlc.narg(result_id)::uuid IS NULL OR rr.result_id = sqlc.narg(result_id))
  AND (sqlc.narg(id)::uuid IS NULL OR rr.id = sqlc.narg(id))
  AND (@status::text = '' OR rr.status = @status
       OR (@status = 'open' AND rr.status IN ('pending','in_review'))
       OR (@status = 'closed' AND rr.status IN ('changed','unchanged','rejected','cancelled')))
ORDER BY (rr.status IN ('pending','in_review')) DESC, rr.created_at
LIMIT 1000;

-- name: RqInsert :exec
INSERT INTO recheck_requests (id, tenant_id, branch_id, exam_id, result_id, exam_paper_id, enrollment_id, section_id,
                              requested_by, reason, marks_before, grade_before, fee_minor)
VALUES (@id, @tenant_id, @branch_id, @exam_id, @result_id, @exam_paper_id, @enrollment_id, @section_id, @requested_by,
        @reason, NULLIF(@before_x100::bigint, -1)::numeric / 100, NULLIF(@grade_before::text, ''), @fee_minor);

-- name: RqSetInvoice :exec
UPDATE recheck_requests SET invoice_id = @invoice_id, invoice_no = @invoice_no
WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]);

-- name: RqSetStatus :execrows
UPDATE recheck_requests SET status = @status
WHERE tenant_id = @tenant_id AND id = @id AND status = ANY(@from_statuses::text[]);

-- name: RqResolve :exec
UPDATE recheck_requests SET status = @status, marks_after = NULLIF(@after_x100::bigint, -1)::numeric / 100,
    grade_after = NULLIF(@grade_after::text, ''), outcome_note = @outcome_note, reviewed_by = @user_id,
    reviewed_at = @reviewed_at
WHERE tenant_id = @tenant_id AND id = @id;

-- name: RqOpenCount :one
SELECT count(*)::int AS n FROM recheck_requests
WHERE tenant_id = @tenant_id AND exam_id = @exam_id AND status IN ('pending','in_review');

-- name: RqMark :one
SELECT m.id, COALESCE((m.marks_obtained * 100)::bigint, -1)::bigint AS marks_x100, COALESCE(m.grade, '')::text AS grade,
       COALESCE(m.component_marks, '{}'::jsonb)::jsonb AS component_marks, m.is_absent, m.is_exempt
FROM marks m WHERE m.tenant_id = @tenant_id AND m.exam_paper_id = @exam_paper_id AND m.enrollment_id = @enrollment_id;

-- name: RqUpdateMark :exec
UPDATE marks SET marks_obtained = NULLIF(@marks_x100::bigint, -1)::numeric / 100,
    component_marks = NULLIF(@component_marks::text, '')::jsonb, grade = NULLIF(@grade::text, ''),
    entered_by = @user_id, version = version + 1
WHERE tenant_id = @tenant_id AND id = @id;
