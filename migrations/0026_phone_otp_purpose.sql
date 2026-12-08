ALTER TABLE wallet_phone_otp_challenges
    ADD COLUMN IF NOT EXISTS purpose TEXT NOT NULL DEFAULT 'phone_verification';

ALTER TABLE wallet_phone_otp_challenges
    DROP CONSTRAINT IF EXISTS wallet_phone_otp_challenges_purpose_check;

ALTER TABLE wallet_phone_otp_challenges
    ADD CONSTRAINT wallet_phone_otp_challenges_purpose_check
    CHECK (purpose IN ('phone_verification', 'login'));

CREATE INDEX IF NOT EXISTS wallet_phone_otp_login_lookup_idx
    ON wallet_phone_otp_challenges(user_id, phone_e164, purpose, created_at DESC)
    WHERE consumed_at IS NULL;
