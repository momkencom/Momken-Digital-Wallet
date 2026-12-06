CREATE TABLE IF NOT EXISTS wallet_users (
    id TEXT PRIMARY KEY,
    email VARCHAR(254) NOT NULL,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL CHECK (role IN ('customer','merchant','agent','operations','admin')),
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','suspended','closed')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS wallet_users_email_lower_unique ON wallet_users (lower(email));

CREATE TABLE IF NOT EXISTS wallets (
    id TEXT PRIMARY KEY,
    owner_user_id TEXT NOT NULL REFERENCES wallet_users(id),
    blnk_balance_id TEXT NOT NULL UNIQUE,
    currency VARCHAR(3) NOT NULL CHECK (currency IN ('YER','SAR','USD')),
    status TEXT NOT NULL DEFAULT 'active' CHECK (status IN ('active','frozen','closed')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS wallets_owner_status_idx ON wallets(owner_user_id,status);

CREATE TABLE IF NOT EXISTS wallet_security_audit (
    id BIGSERIAL PRIMARY KEY,
    actor_user_id TEXT REFERENCES wallet_users(id),
    action TEXT NOT NULL,
    target_type TEXT NOT NULL,
    target_id TEXT NOT NULL,
    correlation_id TEXT NOT NULL DEFAULT '',
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS wallet_security_audit_actor_time_idx ON wallet_security_audit(actor_user_id,occurred_at DESC);
