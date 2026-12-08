ALTER TABLE wallet_users
    DROP CONSTRAINT IF EXISTS wallet_users_status_check;

ALTER TABLE wallet_users
    ADD CONSTRAINT wallet_users_status_check
    CHECK (status IN ('active', 'pending_verification', 'suspended', 'closed'));
