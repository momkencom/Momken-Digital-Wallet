CREATE TABLE IF NOT EXISTS wallet_purchase_refunds (
    id TEXT PRIMARY KEY,
    actor_user_id TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE RESTRICT,
    purchase_id TEXT NOT NULL REFERENCES wallet_purchases(id) ON DELETE RESTRICT,
    idempotency_key TEXT NOT NULL,
    request_fingerprint CHAR(64) NOT NULL,
    reference TEXT NOT NULL UNIQUE CHECK (reference ~ '^purchase_refund_[0-9a-f]{32}$'),
    source_wallet_id TEXT NOT NULL REFERENCES wallets(id) ON DELETE RESTRICT,
    destination_wallet_id TEXT NOT NULL REFERENCES wallets(id) ON DELETE RESTRICT,
    source_balance_id TEXT NOT NULL,
    destination_balance_id TEXT NOT NULL,
    precise_amount NUMERIC(78,0) NOT NULL CHECK (precise_amount > 0),
    amount_precision BIGINT NOT NULL CHECK (amount_precision > 0),
    currency_policy_version BIGINT NOT NULL CHECK (currency_policy_version > 0),
    currency VARCHAR(3) NOT NULL CHECK (currency IN ('YER','SAR','USD')),
    description VARCHAR(240) NOT NULL DEFAULT '',
    status TEXT NOT NULL CHECK (status IN ('initiating','pending','applied','rejected','unknown')),
    blnk_transaction_id TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(actor_user_id,idempotency_key),
    FOREIGN KEY(currency,currency_policy_version) REFERENCES wallet_currency_policies(currency,version),
    CHECK(source_wallet_id <> destination_wallet_id),
    CHECK(source_balance_id <> destination_balance_id)
);

CREATE INDEX IF NOT EXISTS wallet_purchase_refunds_purchase_status_idx
    ON wallet_purchase_refunds(purchase_id,status,created_at,id);
CREATE INDEX IF NOT EXISTS wallet_purchase_refunds_actor_created_idx
    ON wallet_purchase_refunds(actor_user_id,created_at DESC,id DESC);
CREATE INDEX IF NOT EXISTS wallet_purchase_refunds_status_created_idx
    ON wallet_purchase_refunds(status,created_at)
    WHERE status IN ('initiating','pending','unknown');

CREATE OR REPLACE FUNCTION prevent_wallet_purchase_refund_financial_mutation()
RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'purchase refund records cannot be deleted';
    END IF;
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.actor_user_id IS DISTINCT FROM OLD.actor_user_id
       OR NEW.purchase_id IS DISTINCT FROM OLD.purchase_id
       OR NEW.idempotency_key IS DISTINCT FROM OLD.idempotency_key
       OR NEW.request_fingerprint IS DISTINCT FROM OLD.request_fingerprint
       OR NEW.reference IS DISTINCT FROM OLD.reference
       OR NEW.source_wallet_id IS DISTINCT FROM OLD.source_wallet_id
       OR NEW.destination_wallet_id IS DISTINCT FROM OLD.destination_wallet_id
       OR NEW.source_balance_id IS DISTINCT FROM OLD.source_balance_id
       OR NEW.destination_balance_id IS DISTINCT FROM OLD.destination_balance_id
       OR NEW.precise_amount IS DISTINCT FROM OLD.precise_amount
       OR NEW.amount_precision IS DISTINCT FROM OLD.amount_precision
       OR NEW.currency_policy_version IS DISTINCT FROM OLD.currency_policy_version
       OR NEW.currency IS DISTINCT FROM OLD.currency
       OR NEW.description IS DISTINCT FROM OLD.description
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'purchase refund financial details are immutable';
    END IF;
    IF NEW.status IS DISTINCT FROM OLD.status AND NOT (
        (OLD.status = 'initiating' AND NEW.status IN ('pending','unknown','applied','rejected')) OR
        (OLD.status = 'pending' AND NEW.status IN ('unknown','applied','rejected')) OR
        (OLD.status = 'unknown' AND NEW.status IN ('pending','applied','rejected'))
    ) THEN
        RAISE EXCEPTION 'invalid purchase refund status transition';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS wallet_purchase_refunds_immutable_trigger ON wallet_purchase_refunds;
CREATE TRIGGER wallet_purchase_refunds_immutable_trigger
    BEFORE UPDATE OR DELETE ON wallet_purchase_refunds
    FOR EACH ROW EXECUTE FUNCTION prevent_wallet_purchase_refund_financial_mutation();
