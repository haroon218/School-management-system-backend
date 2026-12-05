-- name: InsertFile :exec
INSERT INTO files (id, tenant_id, owner_type, owner_id, bucket_key, file_name, mime, size_bytes, uploaded_by, status)
VALUES (@id, @tenant_id, @owner_type, sqlc.narg(owner_id), @bucket_key, @file_name, @mime, @size_bytes, @uploaded_by, 'pending');

-- name: GetFile :one
SELECT id, owner_type, owner_id, bucket_key, file_name, mime, size_bytes, checksum, uploaded_by, status, created_at
FROM files WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: MarkFileReady :execrows
UPDATE files SET status = 'ready' WHERE tenant_id = @tenant_id AND id = @id AND status = 'pending' AND deleted_at IS NULL;

-- name: SoftDeleteFile :execrows
UPDATE files SET deleted_at = now() WHERE tenant_id = @tenant_id AND id = @id AND deleted_at IS NULL;

-- name: FileReferenced :one
-- A file attached to a student, applicant or employee document, a contract, a notice, homework, a study material or an event photo, or used as the school logo, can't be deleted from here.
SELECT (EXISTS (SELECT 1 FROM student_documents sd WHERE sd.tenant_id = @tenant_id::uuid AND sd.file_id = @id::uuid)
    OR EXISTS (SELECT 1 FROM application_documents ad WHERE ad.tenant_id = @tenant_id::uuid AND ad.file_id = @id::uuid)
    OR EXISTS (SELECT 1 FROM employee_documents ed WHERE ed.tenant_id = @tenant_id::uuid AND ed.file_id = @id::uuid)
    OR EXISTS (SELECT 1 FROM employee_contracts ec WHERE ec.tenant_id = @tenant_id::uuid AND ec.file_id = @id::uuid)
    OR EXISTS (SELECT 1 FROM announcements an WHERE an.tenant_id = @tenant_id::uuid AND @id::uuid = ANY(an.attachments))
    OR EXISTS (SELECT 1 FROM homework hw WHERE hw.tenant_id = @tenant_id::uuid AND @id::uuid = ANY(hw.attachments))
    OR EXISTS (SELECT 1 FROM homework_submissions hs WHERE hs.tenant_id = @tenant_id::uuid AND @id::uuid = ANY(hs.attachments))
    OR EXISTS (SELECT 1 FROM study_materials sm WHERE sm.tenant_id = @tenant_id::uuid AND sm.file_id = @id::uuid)
    OR EXISTS (SELECT 1 FROM event_photos ep WHERE ep.tenant_id = @tenant_id::uuid AND ep.file_id = @id::uuid)
    OR EXISTS (SELECT 1 FROM tenants t WHERE t.id = @tenant_id::uuid AND t.logo_file_id = @id::uuid))::boolean AS used;

-- name: RetagFiles :execrows
-- Hands ready files over to another owner (an applicant's documents become the new student's, D045).
UPDATE files SET owner_type = @to_type, owner_id = @owner_id
WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]) AND owner_type = @from_type AND status = 'ready' AND deleted_at IS NULL;
