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
-- A file attached to a student document or a notice, or used as the school logo, can't be deleted from here.
SELECT (EXISTS (SELECT 1 FROM student_documents sd WHERE sd.tenant_id = @tenant_id::uuid AND sd.file_id = @id::uuid)
    OR EXISTS (SELECT 1 FROM announcements an WHERE an.tenant_id = @tenant_id::uuid AND @id::uuid = ANY(an.attachments))
    OR EXISTS (SELECT 1 FROM tenants t WHERE t.id = @tenant_id::uuid AND t.logo_file_id = @id::uuid))::boolean AS used;
