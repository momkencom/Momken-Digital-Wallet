CREATE TABLE IF NOT EXISTS wallet_merchant_fee_policies (
    currency VARCHAR(3) NOT NULL CHECK (currency IN ('YER','SAR','USD')),
    version BIGINT NOT NULL CHECK (version > 0),
    enabled BOOLEAN NOT NULL DEFAULT false,
    rate_bps INTEGER NOT NULL DEFAULT 0 CHECK (rate_bps BETWEEN 0 AND 10000),
    fixed_amount NUMERIC(78,0) NOT NULL DEFAULT 0 CHECK (fixed_amount >= 0),
    min_amount NUMERIC(78,0) NOT NULL DEFAULT 0 CHECK (min_amount >= 0),
    max_amount NUMERIC(78,0) NOT NULL DEFAULT 0 CHECK (max_amount >= 0),
    rounding_mode TEXT NOT NULL CHECK (rounding_mode IN ('floor')),
    platform_balance_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','approved','retired')),
    created_by TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE RESTRICT,
    approved_by TEXT REFERENCES wallet_users(id) ON DELETE RESTRICT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    approved_at TIMESTAMPTZ,
    effective_from TIMESTAMPTZ,
    effective_to TIMESTAMPTZ,
    PRIMARY KEY(currency,version),
    CHECK (max_amount = 0 OR min_amount <= max_amount),
    CHECK (NOT enabled OR platform_balance_id <> ''),
    CHECK (NOT enabled OR rate_bps > 0 OR fixed_amount > 0 OR min_amount > 0),
    CHECK (enabled OR (rate_bps = 0 AND fixed_amount = 0 AND min_amount = 0 AND max_amount = 0 AND platform_balance_id = '')),
    CHECK (effective_to IS NULL OR effective_from IS NULL OR effective_to > effective_from),
    CHECK (
        (status = 'draft' AND approved_by IS NULL AND approved_at IS NULL AND effective_from IS NULL AND effective_to IS NULL)
        OR
        (status = 'approved' AND approved_by IS NOT NULL AND approved_at IS NOT NULL AND effective_from IS NOT NULL AND effective_to IS NULL)
        OR
        (status = 'retired' AND approved_by IS NOT NULL AND approved_at IS NOT NULL AND effective_from IS NOT NULL AND effective_to IS NOT NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS wallet_fee_policy_one_active_idx
    ON wallet_merchant_fee_policies(currency) WHERE status = 'approved';
CREATE INDEX IF NOT EXISTS wallet_fee_policy_history_idx
    ON wallet_merchant_fee_policies(currency,version DESC);

CREATE OR REPLACE FUNCTION protect_wallet_merchant_fee_policy()
RETURNS trigger AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'merchant fee policies cannot be deleted';
    END IF;
    IF NEW.currency IS DISTINCT FROM OLD.currency
       OR NEW.version IS DISTINCT FROM OLD.version
       OR NEW.enabled IS DISTINCT FROM OLD.enabled
       OR NEW.rate_bps IS DISTINCT FROM OLD.rate_bps
       OR NEW.fixed_amount IS DISTINCT FROM OLD.fixed_amount
       OR NEW.min_amount IS DISTINCT FROM OLD.min_amount
       OR NEW.max_amount IS DISTINCT FROM OLD.max_amount
       OR NEW.rounding_mode IS DISTINCT FROM OLD.rounding_mode
       OR NEW.platform_balance_id IS DISTINCT FROM OLD.platform_balance_id
       OR NEW.created_by IS DISTINCT FROM OLD.created_by
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'merchant fee policy terms are immutable';
    END IF;
    IF NEW.status IS DISTINCT FROM OLD.status AND NOT (
        (OLD.status = 'draft' AND NEW.status = 'approved') OR
        (OLD.status = 'approved' AND NEW.status = 'retired')
    ) THEN
        RAISE EXCEPTION 'invalid merchant fee policy status transition';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS wallet_merchant_fee_policy_immutable_trigger ON wallet_merchant_fee_policies;
CREATE TRIGGER wallet_merchant_fee_policy_immutable_trigger
    BEFORE UPDATE OR DELETE ON wallet_merchant_fee_policies
    FOR EACH ROW EXECUTE FUNCTION protect_wallet_merchant_fee_policy();


ALTER TABLE wallet_purchases
    ADD COLUMN IF NOT EXISTS fee_amount NUMERIC(78,0) NOT NULL DEFAULT 0 CHECK (fee_amount >= 0);
ALTER TABLE wallet_purchases
    ADD COLUMN IF NOT EXISTS merchant_net_amount NUMERIC(78,0) NOT NULL DEFAULT 0 CHECK (merchant_net_amount >= 0);
ALTER TABLE wallet_purchases
    ADD COLUMN IF NOT EXISTS fee_policy_version BIGINT;
ALTER TABLE wallet_purchases
    ADD COLUMN IF NOT EXISTS fee_balance_id TEXT NOT NULL DEFAULT '';

UPDATE wallet_purchases
SET merchant_net_amount = precise_amount
WHERE fee_amount = 0 AND merchant_net_amount = 0;

DO $$

BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='wallet_purchases_fee_allocation_balanced') THEN
        ALTER TABLE wallet_purchases ADD CONSTRAINT wallet_purchases_fee_allocation_balanced
            CHECK (fee_amount + merchant_net_amount = precise_amount);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='wallet_purchases_fee_policy_fk') THEN
        ALTER TABLE wallet_purchases ADD CONSTRAINT wallet_purchases_fee_policy_fk
            FOREIGN KEY(currency,fee_policy_version) REFERENCES wallet_merchant_fee_policies(currency,version);
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname='wallet_purchases_fee_balance_consistent') THEN
        ALTER TABLE wallet_purchases ADD CONSTRAINT wallet_purchases_fee_balance_consistent
            CHECK (
                (fee_amount = 0 AND fee_balance_id = '') OR
                (fee_amount > 0 AND fee_balance_id <> '' AND fee_policy_version IS NOT NULL
                    AND fee_balance_id <> source_balance_id AND fee_balance_id <> destination_balance_id)
            );
    END IF;
END;
$$;

CREATE OR REPLACE FUNCTION protect_wallet_purchase_fee_allocation()
RETURNS trigger AS $$
BEGIN
    IF NEW.fee_amount IS DISTINCT FROM OLD.fee_amount
       OR NEW.merchant_net_amount IS DISTINCT FROM OLD.merchant_net_amount
       OR NEW.fee_policy_version IS DISTINCT FROM OLD.fee_policy_version
       OR NEW.fee_balance_id IS DISTINCT FROM OLD.fee_balance_id THEN
        RAISE EXCEPTION 'merchant purchase fee allocation is immutable';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS wallet_purchase_fee_allocation_immutable_trigger ON wallet_purchases;
CREATE TRIGGER wallet_purchase_fee_allocation_immutable_trigger
    BEFORE UPDATE ON wallet_purchases
    FOR EACH ROW EXECUTE FUNCTION protect_wallet_purchase_fee_allocation();

INSERT INTO wallet_permissions(permission_key,resource,action,description) VALUES
    ('admin.merchant_fees.read','merchant_fees','read','View merchant fee policies and versions'),
    ('admin.merchant_fees.manage','merchant_fees','manage','Create and approve merchant fee policies')
ON CONFLICT(permission_key) DO UPDATE SET
    resource=EXCLUDED.resource, action=EXCLUDED.action, description=EXCLUDED.description;
INSERT INTO wallet_role_permissions(role_key,permission_key)
SELECT 'admin',permission_key FROM wallet_permissions
WHERE permission_key IN ('admin.merchant_fees.read','admin.merchant_fees.manage')
ON CONFLICT(role_key,permission_key) DO NOTHING;
