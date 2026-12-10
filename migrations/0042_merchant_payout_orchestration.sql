-- Merchant payout orchestration foundation. Provider execution is intentionally not implemented.
CREATE TABLE IF NOT EXISTS wallet_merchant_payout_beneficiaries (
 id TEXT PRIMARY KEY,
 merchant_user_id TEXT NOT NULL REFERENCES wallet_merchants(user_id),
 provider_key TEXT NOT NULL CHECK (provider_key ~ '^[a-z][a-z0-9_-]{1,31}$'),
 provider_reference TEXT NOT NULL CHECK (length(provider_reference) BETWEEN 8 AND 160),
 status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','verified','disabled')),
 created_by TEXT NOT NULL REFERENCES wallet_users(id),
 verified_by TEXT REFERENCES wallet_users(id),
 verified_at TIMESTAMPTZ,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 CONSTRAINT wallet_payout_beneficiary_verification CHECK (
  (status='verified' AND verified_by IS NOT NULL AND verified_at IS NOT NULL) OR
  (status<>'verified' AND verified_by IS NULL AND verified_at IS NULL)
 ),
 CONSTRAINT wallet_payout_beneficiary_provider_ref UNIQUE(provider_key,provider_reference)
);
CREATE INDEX IF NOT EXISTS wallet_payout_beneficiary_merchant_idx
 ON wallet_merchant_payout_beneficiaries(merchant_user_id,status,created_at DESC);

CREATE TABLE IF NOT EXISTS wallet_merchant_payouts (
 id TEXT PRIMARY KEY,
 batch_id TEXT NOT NULL UNIQUE REFERENCES wallet_merchant_settlement_batches(id),
 merchant_user_id TEXT NOT NULL REFERENCES wallet_merchants(user_id),
 beneficiary_id TEXT NOT NULL REFERENCES wallet_merchant_payout_beneficiaries(id),
 reconciliation_run_id TEXT NOT NULL REFERENCES wallet_merchant_settlement_reconciliation_runs(id),
 currency VARCHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
 amount NUMERIC(78,0) NOT NULL CHECK (amount > 0),
 amount_precision BIGINT NOT NULL CHECK (amount_precision > 0),
 idempotency_key TEXT NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 128),
 request_fingerprint CHAR(64) NOT NULL CHECK (request_fingerprint ~ '^[0-9a-f]{64}$'),
 status TEXT NOT NULL DEFAULT 'pending_approval' CHECK (status IN ('pending_approval','queued','processing','paid','failed','unknown','cancelled')),
 created_by TEXT NOT NULL REFERENCES wallet_users(id),
 approved_by TEXT REFERENCES wallet_users(id),
 approved_at TIMESTAMPTZ,
 provider_key TEXT,
 provider_payout_reference TEXT,
 failure_code TEXT,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 CONSTRAINT wallet_payout_idempotency UNIQUE(created_by,idempotency_key),
 CONSTRAINT wallet_payout_approval_state CHECK (
  (status='pending_approval' AND approved_by IS NULL AND approved_at IS NULL) OR
  (status<>'pending_approval' AND status<>'cancelled' AND approved_by IS NOT NULL AND approved_at IS NOT NULL AND approved_by<>created_by) OR
  status='cancelled'
 )
);
CREATE INDEX IF NOT EXISTS wallet_merchant_payouts_status_created_idx
 ON wallet_merchant_payouts(status,created_at DESC);
CREATE INDEX IF NOT EXISTS wallet_merchant_payouts_merchant_created_idx
 ON wallet_merchant_payouts(merchant_user_id,created_at DESC);

CREATE TABLE IF NOT EXISTS wallet_merchant_payout_events (
 id TEXT PRIMARY KEY,
 payout_id TEXT NOT NULL REFERENCES wallet_merchant_payouts(id),
 event_type TEXT NOT NULL CHECK (event_type IN ('created','approved','queued','processing','paid','failed','unknown','cancelled')),
 from_status TEXT,
 to_status TEXT NOT NULL,
 actor_user_id TEXT NOT NULL REFERENCES wallet_users(id),
 correlation_id TEXT NOT NULL,
 metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS wallet_merchant_payout_events_payout_idx
 ON wallet_merchant_payout_events(payout_id,created_at,id);

CREATE OR REPLACE FUNCTION guard_wallet_merchant_payout()
RETURNS trigger AS $$
DECLARE batch_status TEXT;
DECLARE batch_merchant TEXT;
DECLARE batch_currency TEXT;
DECLARE batch_amount NUMERIC(78,0);
DECLARE batch_precision BIGINT;
DECLARE reconciliation_status TEXT;
DECLARE latest_run TEXT;
DECLARE beneficiary_status TEXT;
DECLARE beneficiary_merchant TEXT;
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'merchant payouts cannot be deleted'; END IF;
 IF TG_OP='INSERT' THEN
  IF NEW.status<>'pending_approval' OR NEW.approved_by IS NOT NULL OR NEW.approved_at IS NOT NULL THEN
   RAISE EXCEPTION 'payouts must be created pending independent approval';
  END IF;
  SELECT status,merchant_user_id,currency,net_amount,amount_precision INTO batch_status,batch_merchant,batch_currency,batch_amount,batch_precision
   FROM wallet_merchant_settlement_batches WHERE id=NEW.batch_id FOR SHARE;
  IF batch_status<>'approved' OR batch_merchant<>NEW.merchant_user_id OR batch_currency<>NEW.currency OR batch_amount<>NEW.amount OR batch_precision<>NEW.amount_precision THEN
   RAISE EXCEPTION 'payout does not match an approved settlement batch';
  END IF;
  SELECT id,status INTO latest_run,reconciliation_status FROM wallet_merchant_settlement_reconciliation_runs
   WHERE batch_id=NEW.batch_id ORDER BY created_at DESC,id DESC LIMIT 1;
  IF latest_run IS NULL OR latest_run<>NEW.reconciliation_run_id OR reconciliation_status<>'matched' THEN
   RAISE EXCEPTION 'payout requires the latest matched reconciliation';
  END IF;
  SELECT status,merchant_user_id INTO beneficiary_status,beneficiary_merchant
   FROM wallet_merchant_payout_beneficiaries WHERE id=NEW.beneficiary_id FOR SHARE;
  IF beneficiary_status<>'verified' OR beneficiary_merchant<>NEW.merchant_user_id THEN
   RAISE EXCEPTION 'payout beneficiary must be verified for the same merchant';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM wallet_users WHERE id=NEW.created_by AND role='admin' AND status='active') THEN
   RAISE EXCEPTION 'payout maker must be an active administrator';
  END IF;
  RETURN NEW;
 END IF;
 IF NEW.id IS DISTINCT FROM OLD.id OR NEW.batch_id IS DISTINCT FROM OLD.batch_id OR
  NEW.merchant_user_id IS DISTINCT FROM OLD.merchant_user_id OR NEW.beneficiary_id IS DISTINCT FROM OLD.beneficiary_id OR
  NEW.reconciliation_run_id IS DISTINCT FROM OLD.reconciliation_run_id OR NEW.currency IS DISTINCT FROM OLD.currency OR
  NEW.amount IS DISTINCT FROM OLD.amount OR NEW.amount_precision IS DISTINCT FROM OLD.amount_precision OR
  NEW.idempotency_key IS DISTINCT FROM OLD.idempotency_key OR NEW.request_fingerprint IS DISTINCT FROM OLD.request_fingerprint OR
  NEW.created_by IS DISTINCT FROM OLD.created_by OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
  RAISE EXCEPTION 'payout financial details are immutable';
 END IF;
 IF NEW.status=OLD.status THEN
  IF NEW.approved_by IS DISTINCT FROM OLD.approved_by OR NEW.approved_at IS DISTINCT FROM OLD.approved_at OR
   NEW.provider_key IS DISTINCT FROM OLD.provider_key OR NEW.provider_payout_reference IS DISTINCT FROM OLD.provider_payout_reference OR
   NEW.failure_code IS DISTINCT FROM OLD.failure_code THEN RAISE EXCEPTION 'payout metadata is immutable'; END IF;
  RETURN NEW;
 END IF;
 IF OLD.status='pending_approval' AND NEW.status='queued' THEN
  IF NEW.approved_by IS NULL OR NEW.approved_at IS NULL OR NEW.approved_by=OLD.created_by OR
   NOT EXISTS (SELECT 1 FROM wallet_users WHERE id=NEW.approved_by AND role='admin' AND status='active') THEN
   RAISE EXCEPTION 'payout approval requires an independent active administrator';
  END IF;
  RETURN NEW;
 END IF;
 -- No provider execution or terminal result transitions are enabled in this release.
 RAISE EXCEPTION 'payout execution transitions are disabled';
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS wallet_payout_guard ON wallet_merchant_payouts;
CREATE TRIGGER wallet_payout_guard BEFORE INSERT OR UPDATE OR DELETE ON wallet_merchant_payouts
 FOR EACH ROW EXECUTE FUNCTION guard_wallet_merchant_payout();

CREATE OR REPLACE FUNCTION prevent_wallet_merchant_payout_event_mutation()
RETURNS trigger AS $$ BEGIN RAISE EXCEPTION 'merchant payout events are append-only'; END; $$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS wallet_payout_events_immutable ON wallet_merchant_payout_events;
CREATE TRIGGER wallet_payout_events_immutable BEFORE UPDATE OR DELETE ON wallet_merchant_payout_events
 FOR EACH ROW EXECUTE FUNCTION prevent_wallet_merchant_payout_event_mutation();
DROP TRIGGER IF EXISTS wallet_payout_events_no_truncate ON wallet_merchant_payout_events;
CREATE TRIGGER wallet_payout_events_no_truncate BEFORE TRUNCATE ON wallet_merchant_payout_events
 FOR EACH STATEMENT EXECUTE FUNCTION prevent_wallet_merchant_payout_event_mutation();

INSERT INTO wallet_permissions(permission_key,resource,action,description) VALUES
 ('admin.merchant_payouts.read','merchant_payouts','read','Read merchant payout requests and history'),
 ('admin.merchant_payouts.manage','merchant_payouts','manage','Create and cancel merchant payout requests'),
 ('admin.merchant_payouts.approve','merchant_payouts','approve','Approve merchant payout requests')
ON CONFLICT(permission_key) DO UPDATE SET resource=EXCLUDED.resource,action=EXCLUDED.action,description=EXCLUDED.description;
INSERT INTO wallet_role_permissions(role_key,permission_key)
 SELECT 'admin',permission_key FROM wallet_permissions WHERE permission_key IN
 ('admin.merchant_payouts.read','admin.merchant_payouts.manage','admin.merchant_payouts.approve')
ON CONFLICT DO NOTHING;
