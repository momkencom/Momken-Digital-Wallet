ALTER TABLE wallet_auth_sessions
    ADD COLUMN IF NOT EXISTS user_agent TEXT,
    ADD COLUMN IF NOT EXISTS ip_address INET;

CREATE INDEX IF NOT EXISTS wallet_auth_sessions_user_created_idx
    ON wallet_auth_sessions(user_id, created_at DESC);
