ALTER TABLE wallet_users
    ADD COLUMN IF NOT EXISTS first_name VARCHAR(80),
    ADD COLUMN IF NOT EXISTS second_name VARCHAR(80),
    ADD COLUMN IF NOT EXISTS third_name VARCHAR(80),
    ADD COLUMN IF NOT EXISTS last_name VARCHAR(80),
    ADD COLUMN IF NOT EXISTS gender VARCHAR(16);

ALTER TABLE wallet_users
    DROP CONSTRAINT IF EXISTS wallet_users_gender_check;

ALTER TABLE wallet_users
    ADD CONSTRAINT wallet_users_gender_check
    CHECK (gender IS NULL OR gender IN ('male', 'female'));

ALTER TABLE wallet_users
    ALTER COLUMN display_name TYPE VARCHAR(320);

ALTER TABLE wallet_users
    DROP CONSTRAINT IF EXISTS wallet_users_display_name_length_check;

ALTER TABLE wallet_users
    ADD CONSTRAINT wallet_users_display_name_length_check
    CHECK (char_length(display_name) <= 320);
