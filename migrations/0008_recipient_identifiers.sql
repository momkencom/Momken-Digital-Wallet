-- Stable account numbers and verified Yemen mobile aliases for recipient lookup.
CREATE SEQUENCE IF NOT EXISTS wallet_account_number_seq START WITH 100000000000;

ALTER TABLE wallet_users
    ADD COLUMN IF NOT EXISTS account_number TEXT,
    ADD COLUMN IF NOT EXISTS phone_e164 TEXT,
    ADD COLUMN IF NOT EXISTS phone_verified_at TIMESTAMPTZ;

UPDATE wallet_users
SET account_number = lpad(nextval('wallet_account_number_seq')::text, 12, '0')
WHERE account_number IS NULL;

ALTER TABLE wallet_users
    ALTER COLUMN account_number SET DEFAULT lpad(nextval('wallet_account_number_seq')::text, 12, '0'),
    ALTER COLUMN account_number SET NOT NULL;

ALTER TABLE wallet_users
    DROP CONSTRAINT IF EXISTS wallet_users_phone_e164_format_check;
ALTER TABLE wallet_users
    ADD CONSTRAINT wallet_users_phone_e164_format_check
    CHECK (phone_e164 IS NULL OR phone_e164 ~ '^[+]9677[0-9]{8}$');
ALTER TABLE wallet_users
    DROP CONSTRAINT IF EXISTS wallet_users_account_number_format_check;
ALTER TABLE wallet_users
    ADD CONSTRAINT wallet_users_account_number_format_check
    CHECK (account_number ~ '^[0-9]{12}$');
ALTER TABLE wallet_users
    DROP CONSTRAINT IF EXISTS wallet_users_phone_verification_consistency_check;
ALTER TABLE wallet_users
    ADD CONSTRAINT wallet_users_phone_verification_consistency_check
    CHECK (phone_verified_at IS NULL OR phone_e164 IS NOT NULL);

CREATE UNIQUE INDEX IF NOT EXISTS wallet_users_account_number_unique
    ON wallet_users(account_number);
CREATE UNIQUE INDEX IF NOT EXISTS wallet_users_phone_e164_unique
    ON wallet_users(phone_e164) WHERE phone_e164 IS NOT NULL;
CREATE INDEX IF NOT EXISTS wallet_users_verified_phone_idx
    ON wallet_users(phone_e164) WHERE phone_verified_at IS NOT NULL;
