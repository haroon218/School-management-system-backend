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
-- A file attached to a student document can't be deleted from here (delete the document instead).
SELECT EXISTS (SELECT 1 FROM student_documents WHERE tenant_id = @tenant_id AND file_id = @id);
