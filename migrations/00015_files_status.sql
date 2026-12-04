-- +goose Up
-- M24 uploads: a file row is created before the browser uploads (pending) and becomes ready once the object
-- is verified in storage.
ALTER TABLE files ADD COLUMN status text NOT NULL DEFAULT 'ready' CHECK (status IN ('pending','ready'));
CREATE INDEX ix_files__tenant_created ON files (tenant_id, created_at DESC, id DESC) WHERE deleted_at IS NULL;
CREATE INDEX ix_files__pending ON files (created_at) WHERE status = 'pending';

-- +goose Down
DROP INDEX IF EXISTS ix_files__pending;
DROP INDEX IF EXISTS ix_files__tenant_created;
ALTER TABLE files DROP COLUMN IF EXISTS status;
