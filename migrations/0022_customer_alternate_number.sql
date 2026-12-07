ALTER TABLE wallet_users
    ADD COLUMN IF NOT EXISTS alternate_number VARCHAR(10);

ALTER TABLE wallet_users
    DROP CONSTRAINT IF EXISTS wallet_users_alternate_number_format_check;
ALTER TABLE wallet_users
    ADD CONSTRAINT wallet_users_alternate_number_format_check
    CHECK (alternate_number IS NULL OR alternate_number ~ '^[0-9]{10}$');

CREATE UNIQUE INDEX IF NOT EXISTS wallet_users_alternate_number_unique
    ON wallet_users(alternate_number) WHERE alternate_number IS NOT NULL;
