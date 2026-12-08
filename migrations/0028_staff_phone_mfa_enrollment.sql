-- Staff accounts must enroll a verified phone before receiving any operational session.
-- Pending staff can authenticate only to the phone verification endpoints.
UPDATE wallet_users
SET status='pending_verification', updated_at=now()
WHERE role IN ('merchant','agent','operations','admin')
  AND status='active'
  AND (phone_e164 IS NULL OR phone_verified_at IS NULL);

CREATE INDEX IF NOT EXISTS wallet_staff_phone_enrollment_idx
  ON wallet_users(status, role)
  WHERE role IN ('merchant','agent','operations','admin') AND status='pending_verification';
