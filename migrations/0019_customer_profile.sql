ALTER TABLE wallet_users
    ADD COLUMN IF NOT EXISTS display_name VARCHAR(80) NOT NULL DEFAULT '';

ALTER TABLE wallet_users
    DROP CONSTRAINT IF EXISTS wallet_users_display_name_length_check;

ALTER TABLE wallet_users
    ADD CONSTRAINT wallet_users_display_name_length_check
    CHECK (char_length(display_name) <= 80);
