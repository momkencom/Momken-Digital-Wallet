-- Restricted, one-time continuation credentials for phone-first customer onboarding.
-- Tokens are generated with cryptographic randomness by the application; only SHA-256
-- token hashes are persisted. This table does not grant wallet-session privileges.
CREATE TABLE IF NOT EXISTS wallet_onboarding_continuations (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE RESTRICT,
    phone_e164 TEXT NOT NULL CHECK (phone_e164 ~ '^[+]9677[0-9]{8}$'),
    token_hash CHAR(64) NOT NULL UNIQUE CHECK (token_hash ~ '^[0-9a-f]{64}$'),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    consumed_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    CHECK (expires_at > created_at),
    CHECK (consumed_at IS NULL OR consumed_at >= created_at),
    CHECK (revoked_at IS NULL OR revoked_at >= created_at),
    CHECK (consumed_at IS NULL OR revoked_at IS NULL)
);

-- At most one usable continuation per provisional customer. Issuing a replacement
-- must revoke the previous token in the same transaction.
CREATE UNIQUE INDEX IF NOT EXISTS wallet_onboarding_one_live_continuation_uidx
    ON wallet_onboarding_continuations(user_id)
    WHERE consumed_at IS NULL AND revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS wallet_onboarding_continuation_expiry_idx
    ON wallet_onboarding_continuations(expires_at)
    WHERE consumed_at IS NULL AND revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS wallet_onboarding_continuation_phone_idx
    ON wallet_onboarding_continuations(phone_e164, created_at DESC);
