CREATE TABLE IF NOT EXISTS wallet_phone_otp_challenges (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE CASCADE,
    phone_e164 TEXT NOT NULL CHECK (phone_e164 ~ '^[+]9677[0-9]{8}$'),
    code_hash CHAR(64) NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('sending','accepted','unknown','failed','locked','verified')),
    provider_message_id TEXT,
    attempts SMALLINT NOT NULL DEFAULT 0 CHECK (attempts BETWEEN 0 AND 5),
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    consumed_at TIMESTAMPTZ,
    CHECK (expires_at > created_at)
);

CREATE INDEX IF NOT EXISTS wallet_phone_otp_user_phone_created_idx
    ON wallet_phone_otp_challenges(user_id, phone_e164, created_at DESC);
CREATE INDEX IF NOT EXISTS wallet_phone_otp_expiry_idx
    ON wallet_phone_otp_challenges(expires_at)
    WHERE consumed_at IS NULL;
