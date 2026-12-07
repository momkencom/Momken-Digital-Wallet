CREATE TABLE IF NOT EXISTS wallet_merchant_applications (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE RESTRICT,
    business_name VARCHAR(120) NOT NULL CHECK (char_length(business_name) BETWEEN 2 AND 120),
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected')),
    review_reason TEXT NOT NULL DEFAULT '',
    reviewed_by TEXT REFERENCES wallet_users(id) ON DELETE RESTRICT,
    reviewed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((status='pending' AND reviewed_at IS NULL AND reviewed_by IS NULL) OR (status<>'pending' AND reviewed_at IS NOT NULL AND reviewed_by IS NOT NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS wallet_merchant_applications_one_pending_per_user ON wallet_merchant_applications(user_id) WHERE status='pending';
CREATE INDEX IF NOT EXISTS wallet_merchant_applications_created_idx ON wallet_merchant_applications(created_at DESC);
CREATE TABLE IF NOT EXISTS wallet_merchants (
    user_id TEXT PRIMARY KEY REFERENCES wallet_users(id) ON DELETE RESTRICT,
    business_name VARCHAR(120) NOT NULL CHECK (char_length(business_name) BETWEEN 2 AND 120),
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','suspended')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS wallet_merchant_points (
    id TEXT PRIMARY KEY,
    merchant_user_id TEXT NOT NULL REFERENCES wallet_merchants(user_id) ON DELETE RESTRICT,
    point_number VARCHAR(12) NOT NULL UNIQUE CHECK (point_number ~ '^[0-9]{6,12}$'),
    name VARCHAR(80) NOT NULL CHECK (char_length(name) BETWEEN 2 AND 80),
    description VARCHAR(240) NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','suspended')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS wallet_merchant_points_owner_status_idx ON wallet_merchant_points(merchant_user_id,status);
INSERT INTO wallet_permissions(permission_key,resource,action,description) VALUES
 ('admin.merchants.read','merchants','read','View merchant applications and merchant accounts'),
 ('admin.merchants.manage','merchants','manage','Review merchant applications and activate merchant accounts')
ON CONFLICT(permission_key) DO UPDATE SET resource=EXCLUDED.resource,action=EXCLUDED.action,description=EXCLUDED.description;
INSERT INTO wallet_role_permissions(role_key,permission_key) SELECT 'admin',permission_key FROM wallet_permissions WHERE permission_key IN ('admin.merchants.read','admin.merchants.manage') ON CONFLICT(role_key,permission_key) DO NOTHING;
