-- Currency precision and amount limits are business-approved policy, never defaults.
CREATE TABLE IF NOT EXISTS wallet_currency_policies (
    currency VARCHAR(3) NOT NULL CHECK (currency IN ('YER','SAR','USD')),
    version BIGINT NOT NULL CHECK (version > 0),
    precision BIGINT CHECK (precision > 0),
    min_amount NUMERIC(78,0) CHECK (min_amount > 0),
    max_amount NUMERIC(78,0) CHECK (max_amount > 0),
    rounding_mode TEXT NOT NULL DEFAULT 'reject' CHECK (rounding_mode IN ('reject')),
    status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','approved','retired')),
    effective_from TIMESTAMPTZ,
    effective_to TIMESTAMPTZ,
    approved_by TEXT REFERENCES wallet_users(id),
    approved_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY(currency, version),
    CHECK (max_amount IS NULL OR min_amount IS NULL OR max_amount >= min_amount),
    CHECK (effective_to IS NULL OR effective_from IS NULL OR effective_to > effective_from),
    CHECK ((status = 'draft' AND approved_by IS NULL AND approved_at IS NULL) OR
           (status IN ('approved','retired') AND precision IS NOT NULL AND min_amount IS NOT NULL AND max_amount IS NOT NULL AND effective_from IS NOT NULL AND approved_by IS NOT NULL AND approved_at IS NOT NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS wallet_currency_policy_one_active_idx
    ON wallet_currency_policies(currency) WHERE status = 'approved';

-- Draft rows deliberately contain no precision or limits. They block accidental assumptions.
INSERT INTO wallet_currency_policies(currency, version, rounding_mode, status)
VALUES ('YER',1,'reject','draft'),('SAR',1,'reject','draft'),('USD',1,'reject','draft')
ON CONFLICT(currency,version) DO NOTHING;

ALTER TABLE wallet_transfers
    ADD COLUMN IF NOT EXISTS currency_policy_version BIGINT;

ALTER TABLE wallet_transfers
    ADD CONSTRAINT wallet_transfers_currency_policy_fk
    FOREIGN KEY(currency, currency_policy_version)
    REFERENCES wallet_currency_policies(currency, version)
    NOT VALID;

-- New transfer records must carry the exact policy version used for the ledger amount.
ALTER TABLE wallet_transfers
    ADD CONSTRAINT wallet_transfers_currency_policy_version_required
    CHECK (currency_policy_version IS NOT NULL) NOT VALID;
