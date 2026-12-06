ALTER TABLE wallet_users
    ADD COLUMN IF NOT EXISTS blnk_identity_id TEXT,
    ADD COLUMN IF NOT EXISTS blnk_identity_state TEXT NOT NULL DEFAULT 'not_started',
    ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now();

ALTER TABLE wallet_users DROP CONSTRAINT IF EXISTS wallet_users_blnk_identity_state_check;
ALTER TABLE wallet_users ADD CONSTRAINT wallet_users_blnk_identity_state_check
    CHECK (blnk_identity_state IN ('not_started','creating','ready','unknown'));

CREATE UNIQUE INDEX IF NOT EXISTS wallet_users_blnk_identity_id_unique
    ON wallet_users(blnk_identity_id) WHERE blnk_identity_id IS NOT NULL;

ALTER TABLE wallets
    ALTER COLUMN blnk_balance_id DROP NOT NULL,
    ADD COLUMN IF NOT EXISTS provisioning_state TEXT NOT NULL DEFAULT 'ready',
    ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now();

ALTER TABLE wallets DROP CONSTRAINT IF EXISTS wallets_provisioning_state_check;
ALTER TABLE wallets ADD CONSTRAINT wallets_provisioning_state_check
    CHECK (provisioning_state IN ('pending','creating','ready','unknown'));

CREATE UNIQUE INDEX IF NOT EXISTS wallets_owner_currency_unique
    ON wallets(owner_user_id,currency);
