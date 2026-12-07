CREATE TABLE IF NOT EXISTS wallet_staff_invitations (
 id TEXT PRIMARY KEY,
 email VARCHAR(254) NOT NULL,
 role TEXT NOT NULL CHECK (role IN ($$merchant$$,$$agent$$,$$operations$$,$$admin$$)),
 token_hash CHAR(64) NOT NULL UNIQUE,
 invited_by TEXT NOT NULL REFERENCES wallet_users(id),
 expires_at TIMESTAMPTZ NOT NULL,
 accepted_at TIMESTAMPTZ,
 revoked_at TIMESTAMPTZ,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS wallet_staff_invitations_pending_idx ON wallet_staff_invitations(expires_at) WHERE accepted_at IS NULL AND revoked_at IS NULL;
