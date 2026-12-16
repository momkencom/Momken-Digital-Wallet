CREATE TABLE IF NOT EXISTS wallet_phone_pre_auth_challenges (
    id TEXT PRIMARY KEY,
    phone_e164 TEXT NOT NULL CHECK (phone_e164 ~ '^[+]9677[0-9]{8}$'),
    purpose TEXT NOT NULL DEFAULT 'pre_auth_login' CHECK (purpose = 'pre_auth_login'),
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

CREATE INDEX IF NOT EXISTS wallet_phone_pre_auth_phone_created_idx
    ON wallet_phone_pre_auth_challenges(phone_e164, created_at DESC);
CREATE INDEX IF NOT EXISTS wallet_phone_pre_auth_expiry_idx
    ON wallet_phone_pre_auth_challenges(expires_at)
    WHERE consumed_at IS NULL;
