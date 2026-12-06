CREATE TABLE IF NOT EXISTS wallet_synthetic_fundings (
    id TEXT PRIMARY KEY,
    actor_user_id TEXT NOT NULL REFERENCES wallet_users(id),
    idempotency_key TEXT NOT NULL,
    request_fingerprint CHAR(64) NOT NULL,
    reference TEXT NOT NULL UNIQUE,
    wallet_id TEXT NOT NULL REFERENCES wallets(id),
    source_balance_id TEXT NOT NULL,
    destination_balance_id TEXT NOT NULL,
    precise_amount NUMERIC(78,0) NOT NULL CHECK (precise_amount > 0),
    amount_precision BIGINT NOT NULL CHECK (amount_precision > 0),
    currency_policy_version BIGINT NOT NULL,
    currency VARCHAR(3) NOT NULL CHECK (currency IN ('YER','SAR','USD')),
    status TEXT NOT NULL CHECK (status IN ('initiating','pending','applied','rejected','unknown')),
    blnk_transaction_id TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(actor_user_id,idempotency_key),
    FOREIGN KEY(currency,currency_policy_version) REFERENCES wallet_currency_policies(currency,version),
    CHECK(source_balance_id <> destination_balance_id)
);
CREATE INDEX IF NOT EXISTS wallet_synthetic_fundings_status_idx
    ON wallet_synthetic_fundings(status,created_at)
    WHERE status IN ('initiating','pending','unknown');
