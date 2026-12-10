-- Tokenized beneficiary onboarding with independent verification and immutable history.
ALTER TABLE wallet_merchant_payout_beneficiaries
 ADD COLUMN IF NOT EXISTS idempotency_key TEXT,
 ADD COLUMN IF NOT EXISTS request_fingerprint CHAR(64),
 ADD COLUMN IF NOT EXISTS verification_method TEXT,
 ADD COLUMN IF NOT EXISTS verification_reference TEXT,
 ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT now();
ALTER TABLE wallet_merchant_payout_beneficiaries
 ADD CONSTRAINT wallet_beneficiary_idempotency_unique UNIQUE(created_by,idempotency_key);
ALTER TABLE wallet_merchant_payout_beneficiaries
 ADD CONSTRAINT wallet_beneficiary_fingerprint_check CHECK (request_fingerprint IS NULL OR request_fingerprint ~ '^[0-9a-f]{64}$');
ALTER TABLE wallet_merchant_payout_beneficiaries
 ADD CONSTRAINT wallet_beneficiary_verification_method_check CHECK (verification_method IS NULL OR verification_method IN ('provider_confirmation','document_review','test_payout'));
ALTER TABLE wallet_merchant_payout_beneficiaries
 ADD CONSTRAINT wallet_beneficiary_verification_evidence_check CHECK (
  (status='verified' AND verification_method IS NOT NULL AND verification_reference IS NOT NULL AND verified_by IS NOT NULL AND verified_at IS NOT NULL) OR
  (status<>'verified' AND verification_method IS NULL AND verification_reference IS NULL AND verified_by IS NULL AND verified_at IS NULL)
 );

CREATE TABLE IF NOT EXISTS wallet_merchant_beneficiary_events (
 id TEXT PRIMARY KEY,
 beneficiary_id TEXT NOT NULL REFERENCES wallet_merchant_payout_beneficiaries(id),
 event_type TEXT NOT NULL CHECK(event_type IN ('submitted','verified','disabled')),
 from_status TEXT,
 to_status TEXT NOT NULL CHECK(to_status IN ('pending','verified','disabled')),
 actor_user_id TEXT NOT NULL REFERENCES wallet_users(id),
 verification_method TEXT,
 verification_reference TEXT,
 correlation_id TEXT NOT NULL,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS wallet_merchant_beneficiary_events_beneficiary_idx
 ON wallet_merchant_beneficiary_events(beneficiary_id,created_at,id);

CREATE OR REPLACE FUNCTION guard_wallet_merchant_beneficiary()
RETURNS trigger AS $$
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'beneficiary references cannot be deleted'; END IF;
 IF TG_OP='INSERT' THEN
  IF NEW.status<>'pending' OR NEW.verified_by IS NOT NULL OR NEW.verified_at IS NOT NULL OR NEW.verification_method IS NOT NULL OR NEW.verification_reference IS NOT NULL THEN
   RAISE EXCEPTION 'beneficiary must begin pending independent verification';
  END IF;
  IF NOT EXISTS(SELECT 1 FROM wallet_users WHERE id=NEW.created_by AND role='admin' AND status='active') THEN RAISE EXCEPTION 'beneficiary maker must be active administrator'; END IF;
  RETURN NEW;
 END IF;
 IF NEW.id IS DISTINCT FROM OLD.id OR NEW.merchant_user_id IS DISTINCT FROM OLD.merchant_user_id OR
  NEW.provider_key IS DISTINCT FROM OLD.provider_key OR NEW.provider_reference IS DISTINCT FROM OLD.provider_reference OR
  NEW.created_by IS DISTINCT FROM OLD.created_by OR NEW.created_at IS DISTINCT FROM OLD.created_at OR
  NEW.idempotency_key IS DISTINCT FROM OLD.idempotency_key OR NEW.request_fingerprint IS DISTINCT FROM OLD.request_fingerprint THEN
  RAISE EXCEPTION 'beneficiary identity and provider reference are immutable; submit a new version instead';
 END IF;
 IF NEW.status=OLD.status THEN
  IF NEW.verified_by IS DISTINCT FROM OLD.verified_by OR NEW.verified_at IS DISTINCT FROM OLD.verified_at OR
   NEW.verification_method IS DISTINCT FROM OLD.verification_method OR NEW.verification_reference IS DISTINCT FROM OLD.verification_reference THEN
   RAISE EXCEPTION 'beneficiary verification evidence is immutable';
  END IF;
  RETURN NEW;
 END IF;
 IF OLD.status='pending' AND NEW.status='verified' THEN
  IF NEW.verified_by IS NULL OR NEW.verified_at IS NULL OR NEW.verified_by=OLD.created_by OR
   NEW.verification_method IS NULL OR NEW.verification_reference IS NULL OR
   NOT EXISTS(SELECT 1 FROM wallet_users WHERE id=NEW.verified_by AND role='admin' AND status='active') THEN
   RAISE EXCEPTION 'beneficiary verification requires independent active administrator and evidence';
  END IF;
  RETURN NEW;
 END IF;
 IF OLD.status='verified' AND NEW.status='disabled' THEN
  IF NEW.verified_by IS NOT NULL OR NEW.verified_at IS NOT NULL OR NEW.verification_method IS NOT NULL OR NEW.verification_reference IS NOT NULL THEN
   RAISE EXCEPTION 'disabled beneficiary must clear active verification fields';
  END IF;
  RETURN NEW;
 END IF;
 RAISE EXCEPTION 'invalid beneficiary lifecycle transition';
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS wallet_beneficiary_guard ON wallet_merchant_payout_beneficiaries;
CREATE TRIGGER wallet_beneficiary_guard BEFORE INSERT OR UPDATE OR DELETE ON wallet_merchant_payout_beneficiaries
 FOR EACH ROW EXECUTE FUNCTION guard_wallet_merchant_beneficiary();

CREATE OR REPLACE FUNCTION prevent_wallet_merchant_beneficiary_event_mutation()
RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'beneficiary events are append-only'; END; $$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS wallet_beneficiary_events_immutable ON wallet_merchant_beneficiary_events;
CREATE TRIGGER wallet_beneficiary_events_immutable BEFORE UPDATE OR DELETE ON wallet_merchant_beneficiary_events
 FOR EACH ROW EXECUTE FUNCTION prevent_wallet_merchant_beneficiary_event_mutation();
DROP TRIGGER IF EXISTS wallet_beneficiary_events_no_truncate ON wallet_merchant_beneficiary_events;
CREATE TRIGGER wallet_beneficiary_events_no_truncate BEFORE TRUNCATE ON wallet_merchant_beneficiary_events
 FOR EACH STATEMENT EXECUTE FUNCTION prevent_wallet_merchant_beneficiary_event_mutation();

INSERT INTO wallet_permissions(permission_key,resource,action,description) VALUES
 ('admin.merchant_beneficiaries.read','merchant_beneficiaries','read','Read merchant beneficiary references and verification history'),
 ('admin.merchant_beneficiaries.manage','merchant_beneficiaries','manage','Submit and disable merchant beneficiary references'),
 ('admin.merchant_beneficiaries.verify','merchant_beneficiaries','verify','Independently verify merchant beneficiary references')
ON CONFLICT(permission_key) DO UPDATE SET resource=EXCLUDED.resource,action=EXCLUDED.action,description=EXCLUDED.description;
INSERT INTO wallet_role_permissions(role_key,permission_key)
 SELECT 'admin',permission_key FROM wallet_permissions WHERE permission_key IN
 ('admin.merchant_beneficiaries.read','admin.merchant_beneficiaries.manage','admin.merchant_beneficiaries.verify')
ON CONFLICT DO NOTHING;
