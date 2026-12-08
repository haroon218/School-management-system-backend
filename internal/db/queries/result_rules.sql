-- Result rule sets (E1, D094).

-- name: RrList :many
SELECT r.id, r.name, r.is_default, r.pass_mode, (r.pass_percent * 100)::bigint AS pass_percent_x100, r.pass_subjects,
       r.pass_subject_ids, COALESCE((r.aggregate_min_percent * 100)::bigint, -1)::bigint AS aggregate_min_x100,
       COALESCE(r.supplementary_max, -1)::int AS supplementary_max, r.grace_enabled,
       (r.grace_max_percent * 100)::bigint AS grace_max_percent_x100, r.grace_max_subjects, r.medical_policy,
       r.round_marks, r.rank_method, r.rank_passed_only, r.updated_at,
       COALESCE((SELECT array_agg(l.class_level_id ORDER BY l.class_level_id) FROM result_rule_levels l
                 WHERE l.rule_set_id = r.id), '{}')::uuid[] AS class_level_ids
FROM result_rule_sets r
WHERE r.tenant_id = @tenant_id
ORDER BY r.is_default DESC, r.name;

-- name: RrExists :one
SELECT EXISTS (SELECT 1 FROM result_rule_sets WHERE tenant_id = @tenant_id AND id = @id)::bool;

-- name: RrCount :one
SELECT count(*)::int AS n FROM result_rule_sets WHERE tenant_id = @tenant_id;

-- name: RrNameTaken :one
SELECT EXISTS (SELECT 1 FROM result_rule_sets WHERE tenant_id = @tenant_id AND lower(name) = lower(@name::text)
               AND id <> @id)::bool;

-- name: RrClearDefault :exec
UPDATE result_rule_sets SET is_default = false WHERE tenant_id = @tenant_id AND is_default AND id <> @id;

-- name: RrUpsert :exec
INSERT INTO result_rule_sets (id, tenant_id, name, is_default, pass_mode, pass_percent, pass_subjects, pass_subject_ids,
    aggregate_min_percent, supplementary_max, grace_enabled, grace_max_percent, grace_max_subjects, medical_policy,
    round_marks, rank_method, rank_passed_only, created_by, updated_by)
VALUES (@id, @tenant_id, @name, @is_default, @pass_mode, (@pass_percent_x100::bigint)::numeric / 100, @pass_subjects,
    @pass_subject_ids::uuid[], (NULLIF(@aggregate_min_x100::bigint, -1))::numeric / 100, NULLIF(@supplementary_max::int, -1),
    @grace_enabled, (@grace_max_percent_x100::bigint)::numeric / 100, @grace_max_subjects, @medical_policy, @round_marks,
    @rank_method, @rank_passed_only, @user_id, @user_id)
ON CONFLICT (id) DO UPDATE SET name = EXCLUDED.name, is_default = EXCLUDED.is_default, pass_mode = EXCLUDED.pass_mode,
    pass_percent = EXCLUDED.pass_percent, pass_subjects = EXCLUDED.pass_subjects,
    pass_subject_ids = EXCLUDED.pass_subject_ids, aggregate_min_percent = EXCLUDED.aggregate_min_percent,
    supplementary_max = EXCLUDED.supplementary_max, grace_enabled = EXCLUDED.grace_enabled,
    grace_max_percent = EXCLUDED.grace_max_percent, grace_max_subjects = EXCLUDED.grace_max_subjects,
    medical_policy = EXCLUDED.medical_policy, round_marks = EXCLUDED.round_marks, rank_method = EXCLUDED.rank_method,
    rank_passed_only = EXCLUDED.rank_passed_only, updated_by = EXCLUDED.updated_by, updated_at = now();

-- name: RrClearLevels :exec
DELETE FROM result_rule_levels WHERE tenant_id = @tenant_id AND (rule_set_id = @rule_set_id OR class_level_id = ANY(@class_level_ids::uuid[]));

-- name: RrAddLevels :exec
INSERT INTO result_rule_levels (tenant_id, rule_set_id, class_level_id)
SELECT @tenant_id, @rule_set_id, unnest(@class_level_ids::uuid[]);

-- name: RrLevelsValid :one
SELECT count(*)::int AS n FROM class_levels WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]);

-- name: RrSubjectsValid :one
SELECT count(*)::int AS n FROM subjects WHERE tenant_id = @tenant_id AND id = ANY(@ids::uuid[]);

-- name: RrDelete :execrows
DELETE FROM result_rule_sets WHERE tenant_id = @tenant_id AND id = @id AND NOT is_default;

-- name: RrClassLevels :many
SELECT c.id AS class_id, COALESCE(c.class_level_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS class_level_id
FROM classes c WHERE c.tenant_id = @tenant_id AND c.id = ANY(@class_ids::uuid[]);
