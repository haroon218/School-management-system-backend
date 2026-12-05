-- M22 Documents & certificates (2.7, D040).

-- name: DocTemplates :many
SELECT * FROM document_templates
WHERE tenant_id = @tenant_id AND (@include_inactive::bool OR is_active)
ORDER BY type, name;

-- name: DocTemplate :one
SELECT * FROM document_templates WHERE tenant_id = @tenant_id AND id = @id;

-- name: DocTemplateNames :many
SELECT name FROM document_templates WHERE tenant_id = @tenant_id;

-- name: DocCreateTemplate :one
INSERT INTO document_templates (id, tenant_id, type, name, title, body, signatory, page_size, orientation, is_active,
                                created_by, updated_by)
VALUES (@id, @tenant_id, @type, @name, @title, @body, @signatory, @page_size, @orientation, @is_active,
        sqlc.narg(actor), sqlc.narg(actor))
RETURNING *;

-- name: DocUpdateTemplate :one
UPDATE document_templates
SET type = @type, name = @name, title = @title, body = @body, signatory = @signatory, page_size = @page_size,
    orientation = @orientation, is_active = @is_active, updated_by = sqlc.narg(actor)
WHERE tenant_id = @tenant_id AND id = @id
RETURNING *;

-- name: DocDeleteTemplate :execrows
DELETE FROM document_templates WHERE tenant_id = @tenant_id AND id = @id;

-- name: DocHeader :one
-- School and branch details printed on a certificate.
SELECT tn.name AS school_name, tn.slug::text AS slug, tn.timezone, COALESCE(tn.motto, '')::text AS motto,
       COALESCE(tn.affiliation, '')::text AS affiliation, b.name AS branch_name, b.address,
       COALESCE(b.phone, '')::text AS phone, COALESCE(b.email::text, '')::text AS email,
       COALESCE((SELECT e.full_name FROM employees e WHERE e.id = b.principal_employee_id), '')::text AS principal_name
FROM branches b JOIN tenants tn ON tn.id = b.tenant_id
WHERE b.tenant_id = @tenant_id AND b.id = @branch_id AND b.deleted_at IS NULL;

-- name: DocStudents :many
-- Certificate details of students: the latest enrolment and the father or primary contact.
SELECT st.id, st.branch_id, st.admission_no, st.first_name, st.last_name, st.full_name, st.dob, st.gender,
       st.admission_date, st.status,
       COALESCE(g.full_name, '')::text AS guardian_name, COALESCE(g.relationship, '')::text AS guardian_relationship,
       COALESCE(en.class_name, '')::text AS class_name, COALESCE(en.section_name, '')::text AS section_name,
       COALESCE(en.roll_no, '')::text AS roll_no, COALESCE(en.year_name, '')::text AS year_name,
       en.left_on
FROM students st
LEFT JOIN LATERAL (
    SELECT gu.full_name, sg.relationship FROM student_guardians sg JOIN guardians gu ON gu.id = sg.guardian_id
    WHERE sg.student_id = st.id AND gu.deleted_at IS NULL
    ORDER BY sg.relationship = 'father' DESC, sg.is_primary_contact DESC, sg.created_at LIMIT 1
) g ON true
LEFT JOIN LATERAL (
    SELECT c.name AS class_name, s.name AS section_name, e.roll_no, y.name AS year_name, e.left_on
    FROM enrollments e JOIN academic_years y ON y.id = e.academic_year_id JOIN classes c ON c.id = e.class_id
    LEFT JOIN sections s ON s.id = e.section_id
    WHERE e.student_id = st.id AND e.status <> 'transferred'
    ORDER BY y.start_date DESC LIMIT 1
) en ON true
WHERE st.tenant_id = @tenant_id AND st.id = ANY(@ids::uuid[]) AND st.deleted_at IS NULL;

-- name: DocInsertIssued :one
INSERT INTO issued_documents (id, tenant_id, branch_id, template_id, type, title, serial_no, subject_id, subject_name,
                              subject_ref, vars, html, verification_code, issued_by, issued_at)
VALUES (@id, @tenant_id, @branch_id, @template_id, @type, @title, @serial_no, @subject_id, @subject_name,
        @subject_ref, @vars, @html, @verification_code, sqlc.narg(issued_by), @issued_at)
RETURNING *;

-- name: DocIssuedList :many
SELECT d.id, d.branch_id, d.template_id, d.type, d.title, d.serial_no, d.subject_id, d.subject_name, d.subject_ref,
       d.verification_code, d.issued_at, d.revoked_at, d.revoke_reason,
       COALESCE(u.full_name, '')::text AS issued_by_name
FROM issued_documents d LEFT JOIN users u ON u.id = d.issued_by
WHERE d.tenant_id = @tenant_id
  AND (sqlc.narg(branch_id)::uuid IS NULL OR d.branch_id = sqlc.narg(branch_id)::uuid)
  AND (sqlc.narg(branch_ids)::uuid[] IS NULL OR d.branch_id = ANY(sqlc.narg(branch_ids)::uuid[]))
  AND (sqlc.narg(type)::text IS NULL OR d.type = sqlc.narg(type)::text)
  AND (sqlc.narg(subject_id)::uuid IS NULL OR d.subject_id = sqlc.narg(subject_id)::uuid)
  AND (sqlc.narg(state)::text IS NULL OR (sqlc.narg(state)::text = 'revoked') = (d.revoked_at IS NOT NULL))
  AND (sqlc.narg(q)::text IS NULL OR d.subject_name ILIKE '%' || sqlc.narg(q) || '%'
       OR d.serial_no ILIKE '%' || sqlc.narg(q) || '%' OR d.subject_ref ILIKE '%' || sqlc.narg(q) || '%')
  AND (sqlc.narg(cursor_ts)::timestamptz IS NULL OR (d.issued_at, d.id) < (sqlc.narg(cursor_ts)::timestamptz, sqlc.narg(cursor_id)::uuid))
ORDER BY d.issued_at DESC, d.id DESC
LIMIT @lim;

-- name: DocIssued :one
SELECT d.*, COALESCE(u.full_name, '')::text AS issued_by_name
FROM issued_documents d LEFT JOIN users u ON u.id = d.issued_by
WHERE d.tenant_id = @tenant_id AND d.id = @id;

-- name: DocIssuedMany :many
SELECT * FROM issued_documents WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]) ORDER BY serial_no;

-- name: DocRevoke :one
UPDATE issued_documents SET revoked_at = @revoked_at, revoked_by = sqlc.narg(revoked_by), revoke_reason = @revoke_reason
WHERE tenant_id = @tenant_id AND id = @id AND revoked_at IS NULL
RETURNING *;

-- name: DocPublicTenant :one
-- Public verification: the school by slug (tenants has no RLS).
SELECT id, name FROM tenants WHERE slug = @slug AND deleted_at IS NULL;

-- name: DocVerify :one
SELECT d.type, d.title, d.serial_no, d.subject_name, d.issued_at, d.revoked_at, b.name AS branch_name
FROM issued_documents d JOIN branches b ON b.id = d.branch_id
WHERE d.tenant_id = @tenant_id AND d.verification_code = upper(@code::text);
