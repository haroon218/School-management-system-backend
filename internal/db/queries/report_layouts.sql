-- Report card designer (E7, D100): layouts per class level, remarks bank, issue date, acknowledgements.

-- name: RlList :many
SELECT l.id, l.name, l.is_default, l.blocks, l.heading, l.footer_note, l.signatures, l.updated_at,
       COALESCE((SELECT array_agg(v.class_level_id ORDER BY v.class_level_id) FROM report_card_layout_levels v
                 WHERE v.layout_id = l.id), '{}')::uuid[] AS class_level_ids
FROM report_card_layouts l
WHERE l.tenant_id = @tenant_id
ORDER BY l.is_default DESC, l.name;

-- name: RlNameTaken :one
SELECT EXISTS (SELECT 1 FROM report_card_layouts WHERE tenant_id = @tenant_id AND lower(name) = lower(@name::text)
               AND id <> @id)::bool;

-- name: RlClearDefault :exec
UPDATE report_card_layouts SET is_default = false WHERE tenant_id = @tenant_id AND is_default AND id <> @id;

-- name: RlUpsert :exec
INSERT INTO report_card_layouts (id, tenant_id, name, is_default, blocks, heading, footer_note, signatures, created_by, updated_by)
VALUES (@id, @tenant_id, @name, @is_default, @blocks::text[], @heading, @footer_note, @signatures::text[], @user_id, @user_id)
ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, is_default = EXCLUDED.is_default, blocks = EXCLUDED.blocks,
    heading = EXCLUDED.heading, footer_note = EXCLUDED.footer_note, signatures = EXCLUDED.signatures,
    updated_by = EXCLUDED.updated_by, updated_at = now();

-- name: RlClearLevels :exec
DELETE FROM report_card_layout_levels WHERE tenant_id = @tenant_id
  AND (layout_id = @layout_id OR class_level_id = ANY(@class_level_ids::uuid[]));

-- name: RlAddLevels :exec
INSERT INTO report_card_layout_levels (tenant_id, layout_id, class_level_id)
SELECT @tenant_id, @layout_id, unnest(@class_level_ids::uuid[]);

-- name: RlDelete :execrows
DELETE FROM report_card_layouts WHERE tenant_id = @tenant_id AND id = @id AND NOT is_default;

-- name: RlForClasses :many
-- The layout each class prints with: its level's layout, else the default. No row = the built-in layout.
SELECT c.id AS class_id, l.id, l.name, l.is_default, l.blocks, l.heading, l.footer_note, l.signatures
FROM classes c
JOIN report_card_layouts l ON l.tenant_id = c.tenant_id AND l.id = COALESCE(
    (SELECT v.layout_id FROM report_card_layout_levels v WHERE v.tenant_id = c.tenant_id AND v.class_level_id = c.class_level_id),
    (SELECT d.id FROM report_card_layouts d WHERE d.tenant_id = c.tenant_id AND d.is_default))
WHERE c.tenant_id = @tenant_id AND c.id = ANY(@class_ids::uuid[]);

-- ── Remarks bank ─────────────────────────────────────────────────────────

-- name: RbList :many
SELECT b.id, b.body, b.kind, (b.min_percent * 100)::bigint AS min_x100, (b.max_percent * 100)::bigint AS max_x100
FROM remark_bank b WHERE b.tenant_id = @tenant_id
ORDER BY b.max_percent DESC, b.min_percent DESC, b.body;

-- name: RbCount :one
SELECT count(*)::int AS n FROM remark_bank WHERE tenant_id = @tenant_id;

-- name: RbUpsert :execrows
INSERT INTO remark_bank (id, tenant_id, body, kind, min_percent, max_percent, created_by)
VALUES (@id, @tenant_id, @body, @kind, (@min_x100::bigint)::numeric / 100, (@max_x100::bigint)::numeric / 100, @user_id)
ON CONFLICT (id) DO UPDATE SET body = EXCLUDED.body, kind = EXCLUDED.kind, min_percent = EXCLUDED.min_percent,
    max_percent = EXCLUDED.max_percent, updated_at = now()
WHERE remark_bank.tenant_id = EXCLUDED.tenant_id;

-- name: RbExists :one
SELECT EXISTS (SELECT 1 FROM remark_bank WHERE tenant_id = @tenant_id AND id = @id)::bool;

-- name: RbDelete :execrows
DELETE FROM remark_bank WHERE tenant_id = @tenant_id AND id = @id;

-- ── Issue date ───────────────────────────────────────────────────────────

-- name: RlSetExamIssueDate :execrows
UPDATE exams SET report_issue_date = sqlc.narg(issue_date)::date WHERE tenant_id = @tenant_id AND id = @id;

-- name: RlSetAggIssueDate :execrows
UPDATE result_aggregations SET report_issue_date = sqlc.narg(issue_date)::date WHERE tenant_id = @tenant_id AND id = @id;

-- ── Acknowledgements ─────────────────────────────────────────────────────

-- name: AckUpsert :exec
INSERT INTO result_acknowledgements (tenant_id, result_id, user_id, comment, acknowledged_at)
VALUES (@tenant_id, @result_id, @user_id, @comment, @at)
ON CONFLICT (tenant_id, result_id) DO UPDATE SET user_id = EXCLUDED.user_id, comment = EXCLUDED.comment,
    acknowledged_at = EXCLUDED.acknowledged_at, updated_at = now();
