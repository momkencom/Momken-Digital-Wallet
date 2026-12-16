-- Keep newly KYC-approved customers unable to log in until Blnk
-- identity and all supported currency balances are fully provisioned.
ALTER TABLE wallet_users DROP CONSTRAINT IF EXISTS wallet_users_status_check;
ALTER TABLE wallet_users ADD CONSTRAINT wallet_users_status_check
    CHECK (status IN ('active','pending_verification','pending_activation','suspended','closed'));

