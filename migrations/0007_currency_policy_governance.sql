ALTER TABLE wallet_currency_policies
    ADD COLUMN IF NOT EXISTS created_by TEXT REFERENCES wallet_users(id);

CREATE INDEX IF NOT EXISTS wallet_currency_policies_status_idx
    ON wallet_currency_policies(currency,status,version DESC);
