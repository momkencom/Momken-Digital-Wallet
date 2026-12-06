CREATE TABLE IF NOT EXISTS wallet_transfers (
    id TEXT PRIMARY KEY,
    actor_id TEXT NOT NULL,
    idempotency_key TEXT NOT NULL,
    request_fingerprint CHAR(64) NOT NULL,
    reference TEXT NOT NULL UNIQUE,
    source_wallet_id TEXT NOT NULL,
    destination_wallet_id TEXT NOT NULL,
    source_balance_id TEXT NOT NULL,
    destination_balance_id TEXT NOT NULL,
    precise_amount NUMERIC(78,0) NOT NULL CHECK (precise_amount > 0),
    amount_precision BIGINT NOT NULL CHECK (amount_precision > 0),
    currency VARCHAR(3) NOT NULL CHECK (currency IN ('YER','SAR','USD')),
    description TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('initiating','pending','applied','rejected','unknown')),
    blnk_transaction_id TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE (actor_id, idempotency_key),
    CHECK (source_wallet_id <> destination_wallet_id),
    CHECK (source_balance_id <> destination_balance_id)
);

CREATE INDEX IF NOT EXISTS wallet_transfers_status_created_idx
    ON wallet_transfers (status, created_at)
    WHERE status IN ('initiating','pending','unknown');
