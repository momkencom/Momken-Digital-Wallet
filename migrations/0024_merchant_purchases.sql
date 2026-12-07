CREATE TABLE IF NOT EXISTS wallet_purchases (
    id TEXT PRIMARY KEY,
    actor_user_id TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE RESTRICT,
    idempotency_key TEXT NOT NULL,
    request_fingerprint CHAR(64) NOT NULL,
    reference TEXT NOT NULL UNIQUE,
    source_wallet_id TEXT NOT NULL REFERENCES wallets(id) ON DELETE RESTRICT,
    merchant_user_id TEXT NOT NULL REFERENCES wallet_merchants(user_id) ON DELETE RESTRICT,
    merchant_point_id TEXT NOT NULL REFERENCES wallet_merchant_points(id) ON DELETE RESTRICT,
    point_number VARCHAR(12) NOT NULL CHECK (point_number ~ '^[0-9]{6,12}$'),
    source_balance_id TEXT NOT NULL,
    destination_balance_id TEXT NOT NULL,
    precise_amount NUMERIC(78,0) NOT NULL CHECK (precise_amount > 0),
    amount_precision BIGINT NOT NULL CHECK (amount_precision > 0),
    currency_policy_version BIGINT NOT NULL,
    currency VARCHAR(3) NOT NULL CHECK (currency IN ('YER','SAR','USD')),
    description VARCHAR(240) NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('initiating','pending','applied','rejected','unknown')),
    blnk_transaction_id TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(actor_user_id,idempotency_key),
    FOREIGN KEY(currency,currency_policy_version) REFERENCES wallet_currency_policies(currency,version),
    CHECK(source_balance_id <> destination_balance_id)
);
CREATE INDEX IF NOT EXISTS wallet_purchases_merchant_created_idx
    ON wallet_purchases(merchant_user_id,created_at DESC,id DESC);
CREATE INDEX IF NOT EXISTS wallet_purchases_status_created_idx
    ON wallet_purchases(status,created_at)
    WHERE status IN ('initiating','pending','unknown');
