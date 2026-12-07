-- RBAC catalog foundation. This migration defines the existing role vocabulary
-- and permission keys without changing any user's role or enabling new access.
CREATE TABLE IF NOT EXISTS wallet_roles (
    role_key TEXT PRIMARY KEY CHECK (role_key IN ('customer','merchant','agent','operations','admin')),
    description TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS wallet_permissions (
    permission_key TEXT PRIMARY KEY,
    resource TEXT NOT NULL,
    action TEXT NOT NULL,
    description TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT wallet_permissions_key_format CHECK (permission_key ~ '^[a-z][a-z0-9_.-]{2,127}$')
);

CREATE TABLE IF NOT EXISTS wallet_role_permissions (
    role_key TEXT NOT NULL REFERENCES wallet_roles(role_key) ON DELETE RESTRICT,
    permission_key TEXT NOT NULL REFERENCES wallet_permissions(permission_key) ON DELETE RESTRICT,
    granted_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (role_key, permission_key)
);
CREATE INDEX IF NOT EXISTS wallet_role_permissions_permission_idx
    ON wallet_role_permissions(permission_key, role_key);

INSERT INTO wallet_roles(role_key, description) VALUES
    ('customer', 'End-user wallet customer'),
    ('merchant', 'Merchant account'),
    ('agent', 'Operations agent'),
    ('operations', 'Operations team member'),
    ('admin', 'Platform administrator')
ON CONFLICT (role_key) DO UPDATE SET description = EXCLUDED.description;

INSERT INTO wallet_permissions(permission_key, resource, action, description) VALUES
    ('admin.staff.read', 'staff', 'read', 'View staff accounts and their current roles'),
    ('admin.roles.read', 'roles', 'read', 'View role definitions and assigned permission keys'),
    ('admin.roles.manage', 'roles', 'manage', 'Create and change role permission assignments'),
    ('admin.permissions.read', 'permissions', 'read', 'View the permission catalog'),
    ('admin.users.manage', 'users', 'manage', 'Manage staff account role assignments and status'),
    ('admin.customers.read', 'customers', 'read', 'View customer profiles'),
    ('admin.wallets.read', 'wallets', 'read', 'View customer wallets and statements'),
    ('admin.transfers.read', 'transfers', 'read', 'View transfer records'),
    ('admin.audit.read', 'audit', 'read', 'View security and administrative audit events'),
    ('admin.reconciliation.read', 'reconciliation', 'read', 'View reconciliation runs, reports and alerts'),
    ('admin.reconciliation.manage', 'reconciliation', 'manage', 'Acknowledge and operate reconciliation workflows'),
    ('admin.notifications.read', 'notifications', 'read', 'View notification recipients and delivery history'),
    ('admin.notifications.manage', 'notifications', 'manage', 'Manage notification recipients and retries'),
    ('admin.currency_policies.read', 'currency_policies', 'read', 'View currency policies and versions'),
    ('admin.currency_policies.manage', 'currency_policies', 'manage', 'Approve and change currency policies'),
    ('admin.funding.execute', 'funding', 'execute', 'Execute explicitly enabled synthetic funding operations')
ON CONFLICT (permission_key) DO UPDATE SET
    resource = EXCLUDED.resource,
    action = EXCLUDED.action,
    description = EXCLUDED.description;

-- Preserve today's authorization boundary: only the existing admin role receives
-- grants. Other roles remain unprivileged until a separately reviewed policy phase.
INSERT INTO wallet_role_permissions(role_key, permission_key)
SELECT 'admin', permission_key FROM wallet_permissions
ON CONFLICT (role_key, permission_key) DO NOTHING;
