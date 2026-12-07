ALTER TABLE wallet_auth_sessions
    ADD COLUMN IF NOT EXISTS refresh_token_hash CHAR(64),
    ADD COLUMN IF NOT EXISTS refresh_expires_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS replaced_by_token_hash CHAR(64),
    ADD COLUMN IF NOT EXISTS family_id CHAR(64);

CREATE UNIQUE INDEX IF NOT EXISTS wallet_auth_sessions_refresh_hash_unique
    ON wallet_auth_sessions(refresh_token_hash)
    WHERE refresh_token_hash IS NOT NULL;

CREATE INDEX IF NOT EXISTS wallet_auth_sessions_refresh_expiry_idx
    ON wallet_auth_sessions(user_id, refresh_expires_at)
    WHERE revoked_at IS NULL AND refresh_token_hash IS NOT NULL;

ALTER TABLE wallet_auth_sessions
    DROP CONSTRAINT IF EXISTS wallet_auth_sessions_refresh_pair_check;

ALTER TABLE wallet_auth_sessions
    ADD CONSTRAINT wallet_auth_sessions_refresh_pair_check
    CHECK (
        (refresh_token_hash IS NULL AND refresh_expires_at IS NULL AND family_id IS NULL)
        OR (refresh_token_hash IS NOT NULL AND refresh_expires_at IS NOT NULL AND family_id IS NOT NULL AND refresh_expires_at > expires_at)
    );

CREATE INDEX IF NOT EXISTS wallet_auth_sessions_family_idx
    ON wallet_auth_sessions(user_id, family_id)
    WHERE family_id IS NOT NULL AND revoked_at IS NULL;
