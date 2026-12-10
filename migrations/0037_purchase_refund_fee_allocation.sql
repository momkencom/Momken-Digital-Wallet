ALTER TABLE wallet_purchase_refunds
    ADD COLUMN IF NOT EXISTS fee_amount NUMERIC(78,0) NOT NULL DEFAULT 0 CHECK (fee_amount >= 0);
ALTER TABLE wallet_purchase_refunds
    ADD COLUMN IF NOT EXISTS merchant_net_amount NUMERIC(78,0) NOT NULL DEFAULT 0 CHECK (merchant_net_amount >= 0);
ALTER TABLE wallet_purchase_refunds
    ADD COLUMN IF NOT EXISTS fee_policy_version BIGINT;
ALTER TABLE wallet_purchase_refunds
    ADD COLUMN IF NOT EXISTS fee_balance_id TEXT NOT NULL DEFAULT '';

UPDATE wallet_purchase_refunds
SET merchant_net_amount = precise_amount
WHERE fee_amount = 0 AND merchant_net_amount = 0;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='wallet_purchase_refunds_fee_allocation_balanced') THEN
        ALTER TABLE wallet_purchase_refunds ADD CONSTRAINT wallet_purchase_refunds_fee_allocation_balanced
            CHECK (fee_amount + merchant_net_amount = precise_amount);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='wallet_purchase_refunds_fee_policy_fk') THEN
        ALTER TABLE wallet_purchase_refunds ADD CONSTRAINT wallet_purchase_refunds_fee_policy_fk
            FOREIGN KEY(currency,fee_policy_version) REFERENCES wallet_merchant_fee_policies(currency,version);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='wallet_purchase_refunds_fee_balance_consistent') THEN
        ALTER TABLE wallet_purchase_refunds ADD CONSTRAINT wallet_purchase_refunds_fee_balance_consistent
            CHECK (
                (fee_amount = 0 AND fee_balance_id = '') OR
                (fee_amount > 0 AND fee_balance_id <> '' AND fee_policy_version IS NOT NULL
                    AND fee_balance_id <> source_balance_id AND fee_balance_id <> destination_balance_id)
            );
    END IF;
END;
$$;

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
       OR NEW.fee_amount IS DISTINCT FROM OLD.fee_amount
       OR NEW.merchant_net_amount IS DISTINCT FROM OLD.merchant_net_amount
       OR NEW.fee_policy_version IS DISTINCT FROM OLD.fee_policy_version
       OR NEW.fee_balance_id IS DISTINCT FROM OLD.fee_balance_id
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
