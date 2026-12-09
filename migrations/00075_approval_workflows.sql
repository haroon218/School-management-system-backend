-- +goose Up
-- H1 (D104): multi-step approval workflows. A workflow matches a request type and conditions; its steps name who
-- approves (a role, the requester's reporting manager or a named person). Requests snapshot the steps and move
-- step by step; delegations and escalation widen who may act. No workflow = today's single-step approval.

ALTER TABLE employees ADD COLUMN reports_to_id uuid REFERENCES employees(id);
CREATE INDEX ix_employees__reports_to ON employees (reports_to_id) WHERE reports_to_id IS NOT NULL;

CREATE TABLE approval_workflows (
    id                  uuid PRIMARY KEY,
    tenant_id           uuid NOT NULL REFERENCES tenants(id),
    request_type        text NOT NULL,
    name                text NOT NULL CHECK (length(name) BETWEEN 1 AND 80),
    position            int NOT NULL DEFAULT 0,
    is_active           boolean NOT NULL DEFAULT true,
    -- {min_amount_minor, max_amount_minor, min_days, max_days, branch_ids[], department_ids[]}; absent = any
    conditions          jsonb NOT NULL DEFAULT '{}'::jsonb,
    -- [{approver: role|manager|person, role_id, user_id}] in order, 1..5
    steps               jsonb NOT NULL,
    escalate_after_days int CHECK (escalate_after_days BETWEEN 1 AND 60),
    escalate_role_id    uuid REFERENCES roles(id) ON DELETE SET NULL,
    created_by          uuid,
    updated_by          uuid,
    created_at          timestamptz NOT NULL DEFAULT now(),
    updated_at          timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_approval_workflows__type ON approval_workflows (tenant_id, request_type, position);
SELECT setup_tenant_table('approval_workflows');

CREATE TABLE approval_requests (
    id                    uuid PRIMARY KEY,
    tenant_id             uuid NOT NULL REFERENCES tenants(id),
    request_type          text NOT NULL,
    subject_id            uuid NOT NULL,
    branch_id             uuid REFERENCES branches(id),
    workflow_id           uuid REFERENCES approval_workflows(id) ON DELETE SET NULL,
    workflow_name         text NOT NULL,
    title                 text NOT NULL,
    amount_minor          bigint,
    days_halves           int,
    department_id         uuid,
    requested_by          uuid,
    requester_employee_id uuid,
    link                  text NOT NULL DEFAULT '',
    approve_perm          text NOT NULL DEFAULT '',
    steps                 jsonb NOT NULL,
    escalate_after_days   int,
    escalate_role_id      uuid,
    current_step          int NOT NULL DEFAULT 0,
    step_started_at       timestamptz NOT NULL DEFAULT now(),
    escalated_at          timestamptz,
    status                text NOT NULL DEFAULT 'pending'
                          CHECK (status IN ('pending','approved','rejected','withdrawn')),
    decided_at            timestamptz,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX ux_approval_requests__live ON approval_requests (tenant_id, request_type, subject_id)
    WHERE status = 'pending';
CREATE INDEX ix_approval_requests__subject ON approval_requests (tenant_id, request_type, subject_id, created_at DESC);
CREATE INDEX ix_approval_requests__status ON approval_requests (tenant_id, status, created_at DESC);
SELECT setup_tenant_table('approval_requests');

CREATE TABLE approval_actions (
    id           uuid PRIMARY KEY,
    tenant_id    uuid NOT NULL REFERENCES tenants(id),
    request_id   uuid NOT NULL REFERENCES approval_requests(id) ON DELETE CASCADE,
    step         int NOT NULL,
    action       text NOT NULL CHECK (action IN ('approve','reject','withdraw')),
    actor_id     uuid,
    on_behalf_of uuid,
    via          text NOT NULL DEFAULT 'direct' CHECK (via IN ('direct','delegate','escalation','system')),
    note         text NOT NULL DEFAULT '' CHECK (length(note) <= 500),
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ix_approval_actions__request ON approval_actions (request_id, created_at);
SELECT setup_tenant_table('approval_actions');

CREATE TABLE approval_delegations (
    id          uuid PRIMARY KEY,
    tenant_id   uuid NOT NULL REFERENCES tenants(id),
    user_id     uuid NOT NULL,
    delegate_id uuid NOT NULL,
    starts_on   date NOT NULL,
    ends_on     date NOT NULL,
    note        text NOT NULL DEFAULT '' CHECK (length(note) <= 200),
    created_by  uuid,
    created_at  timestamptz NOT NULL DEFAULT now(),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    CHECK (user_id <> delegate_id),
    CHECK (ends_on >= starts_on)
);
CREATE INDEX ix_approval_delegations__dates ON approval_delegations (tenant_id, ends_on);
SELECT setup_tenant_table('approval_delegations');

INSERT INTO permissions (code, module, description) VALUES
    ('approvals.workflow.manage', 'approvals', 'Set up approval workflows and see every approval request'),
    ('approvals.inbox', 'approvals', 'Act on approvals waiting for you and delegate them while away')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'approvals.workflow.manage' FROM roles r
WHERE r.is_system AND r.code IN ('owner','principal')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'approvals.inbox' FROM roles r
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin','accountant','hr_manager','teacher',
                                 'class_teacher','receptionist')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code IN ('approvals.workflow.manage', 'approvals.inbox');
DELETE FROM permissions WHERE code IN ('approvals.workflow.manage', 'approvals.inbox');
DROP TABLE IF EXISTS approval_delegations;
DROP TABLE IF EXISTS approval_actions;
DROP TABLE IF EXISTS approval_requests;
DROP TABLE IF EXISTS approval_workflows;
ALTER TABLE employees DROP COLUMN IF EXISTS reports_to_id;
