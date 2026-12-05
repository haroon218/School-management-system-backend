-- +goose Up
INSERT INTO permissions (code, module, description) VALUES
    ('fees.reminder.send', 'fees', 'Send fee due and overdue reminders to guardians')
ON CONFLICT (code) DO NOTHING;

INSERT INTO role_permissions (tenant_id, role_id, permission_code)
SELECT r.tenant_id, r.id, 'fees.reminder.send'
FROM roles r
WHERE r.is_system AND r.code IN ('owner', 'principal', 'accountant')
ON CONFLICT DO NOTHING;

-- +goose Down
DELETE FROM role_permissions WHERE permission_code = 'fees.reminder.send';
DELETE FROM permissions WHERE code = 'fees.reminder.send';
