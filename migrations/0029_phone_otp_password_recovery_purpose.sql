-- Recovery codes are cryptographically and persistently separated from login and enrollment OTPs.
ALTER TABLE wallet_phone_otp_challenges
    DROP CONSTRAINT IF EXISTS wallet_phone_otp_challenges_purpose_check;

ALTER TABLE wallet_phone_otp_challenges
    ADD CONSTRAINT wallet_phone_otp_challenges_purpose_check
    CHECK (purpose IN ('phone_verification', 'login', 'password_recovery'));

CREATE INDEX IF NOT EXISTS wallet_phone_otp_recovery_lookup_idx
    ON wallet_phone_otp_challenges(user_id, phone_e164, purpose, created_at DESC)
    WHERE consumed_at IS NULL;
