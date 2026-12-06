-- +goose Up
-- 5.5 Platform console (M00/M23): tenant status history for churn, and two read-only views that give the
-- platform console cross-tenant figures without lifting RLS for anything else (D080).

CREATE TABLE tenant_status_events (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    from_status text,
    to_status   text NOT NULL CHECK (to_status IN ('trial','active','past_due','suspended','cancelled','purged')),
    reason      text CHECK (length(reason) <= 500),
    changed_by  uuid REFERENCES users(id),
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_tenant_status_events__tenant ON tenant_status_events (tenant_id, created_at);
CREATE INDEX ix_tenant_status_events__to_created ON tenant_status_events (to_status, created_at);
SELECT setup_global_table('tenant_status_events');

-- Every existing tenant starts its history in its current status at sign-up.
INSERT INTO tenant_status_events (id, tenant_id, from_status, to_status, created_at)
SELECT gen_random_uuid(), t.id, NULL, t.status, t.created_at FROM tenants t;

-- Usage per tenant: counts only, never rows. A view reads its tables with the OWNER's rights, and RLS isn't
-- forced on the owner, so other tenants' rows are counted. Only the platform service selects from it.
CREATE VIEW platform_tenant_usage AS
SELECT t.id AS tenant_id,
       (SELECT count(*) FROM students s WHERE s.tenant_id = t.id AND s.status = 'active' AND s.deleted_at IS NULL) AS students,
       (SELECT count(*) FROM employees e WHERE e.tenant_id = t.id AND e.status IN ('active', 'on_leave') AND e.deleted_at IS NULL) AS staff,
       (SELECT count(*) FROM branches b WHERE b.tenant_id = t.id AND b.status = 'active' AND b.deleted_at IS NULL) AS branches,
       (SELECT count(*) FROM tenant_memberships m WHERE m.tenant_id = t.id AND m.status = 'active') AS users,
       (SELECT max(rt.created_at) FROM refresh_tokens rt WHERE rt.tenant_id = t.id) AS last_active_at
FROM tenants t
WHERE t.deleted_at IS NULL;

-- Each tenant's current subscription (the newest row).
CREATE VIEW platform_subscriptions AS
SELECT DISTINCT ON (s.tenant_id) s.tenant_id, s.plan_id, s.status, s.billing_cycle, s.current_period_start,
       s.current_period_end, s.cancel_at
FROM subscriptions s
ORDER BY s.tenant_id, s.created_at DESC;

-- +goose Down
DROP VIEW IF EXISTS platform_subscriptions;
DROP VIEW IF EXISTS platform_tenant_usage;
DROP TABLE IF EXISTS tenant_status_events;
