-- +goose Up
-- 5.3 Teacher dashboard: a permission to see your own teaching day.
INSERT INTO permissions (code, module, description) VALUES
    ('reports.dashboard.teacher', 'reports', 'See your own teaching day: lessons, registers, marks and homework to check')
ON CONFLICT DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'reports.dashboard.teacher' FROM roles r
WHERE r.is_system AND r.code IN ('owner','principal','branch_admin','teacher','class_teacher')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code = 'reports.dashboard.teacher';
DELETE FROM permissions WHERE code = 'reports.dashboard.teacher';
