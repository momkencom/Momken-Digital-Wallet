CREATE TABLE IF NOT EXISTS wallet_partner_applications (
 id TEXT PRIMARY KEY,
 user_id TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE RESTRICT,
 organization_name VARCHAR(120) NOT NULL CHECK (char_length(organization_name) BETWEEN 2 AND 120),
 partner_type VARCHAR(40) NOT NULL CHECK (char_length(partner_type) BETWEEN 2 AND 40),
 contact_name VARCHAR(120) NOT NULL CHECK (char_length(contact_name) BETWEEN 2 AND 120),
 status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','rejected')),
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 reviewed_at TIMESTAMPTZ,
 reviewed_by TEXT REFERENCES wallet_users(id) ON DELETE RESTRICT,
 review_reason TEXT NOT NULL DEFAULT '',
 CHECK ((status='pending' AND reviewed_at IS NULL AND reviewed_by IS NULL) OR (status<>'pending' AND reviewed_at IS NOT NULL AND reviewed_by IS NOT NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS wallet_partner_applications_one_pending_per_user ON wallet_partner_applications(user_id) WHERE status='pending';
CREATE INDEX IF NOT EXISTS wallet_partner_applications_created_idx ON wallet_partner_applications(created_at DESC);
