-- Cross-cutting audit log.

-- name: InsertAuditLog :exec
INSERT INTO audit_logs (id, tenant_id, actor_user_id, impersonator_id, action, entity_type, entity_id, branch_id,
                        ip, user_agent, before, after, request_id)
VALUES (@id, @tenant_id, @actor_user_id, @impersonator_id, @action, @entity_type, @entity_id, @branch_id,
        @ip, @user_agent, @before, @after, @request_id);
