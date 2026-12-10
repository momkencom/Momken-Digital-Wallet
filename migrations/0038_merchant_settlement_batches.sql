CREATE TABLE IF NOT EXISTS wallet_merchant_settlement_batches (
 id TEXT PRIMARY KEY,
 merchant_user_id TEXT NOT NULL REFERENCES wallet_merchants(user_id),
 currency VARCHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
 cutoff_at TIMESTAMPTZ NOT NULL,
 amount_precision BIGINT NOT NULL CHECK (amount_precision > 0),
 gross_purchase_amount NUMERIC(78,0) NOT NULL CHECK (gross_purchase_amount >= 0),
 purchase_fee_amount NUMERIC(78,0) NOT NULL CHECK (purchase_fee_amount >= 0),
 merchant_net_purchase_amount NUMERIC(78,0) NOT NULL CHECK (merchant_net_purchase_amount >= 0),
 gross_refund_amount NUMERIC(78,0) NOT NULL CHECK (gross_refund_amount >= 0),
 refund_fee_amount NUMERIC(78,0) NOT NULL CHECK (refund_fee_amount >= 0),
 merchant_net_refund_amount NUMERIC(78,0) NOT NULL CHECK (merchant_net_refund_amount >= 0),
 net_amount NUMERIC(78,0) NOT NULL CHECK (net_amount > 0),
 idempotency_key TEXT NOT NULL CHECK (length(idempotency_key) BETWEEN 1 AND 128),
 request_fingerprint CHAR(64) NOT NULL CHECK (request_fingerprint ~ '^[0-9a-f]{64}$'),
 status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','approved','cancelled')),
 created_by TEXT NOT NULL REFERENCES wallet_users(id),
 approved_by TEXT REFERENCES wallet_users(id),
 approved_at TIMESTAMPTZ,
 cancelled_at TIMESTAMPTZ,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 CONSTRAINT wallet_merchant_settlement_purchase_totals CHECK (gross_purchase_amount-purchase_fee_amount=merchant_net_purchase_amount),
 CONSTRAINT wallet_merchant_settlement_refund_totals CHECK (gross_refund_amount-refund_fee_amount=merchant_net_refund_amount),
 CONSTRAINT wallet_merchant_settlement_net_total CHECK (net_amount=merchant_net_purchase_amount-merchant_net_refund_amount),
 CONSTRAINT wallet_merchant_settlement_cutoff_not_future CHECK (cutoff_at<=created_at),
 CONSTRAINT wallet_merchant_settlement_approval_state CHECK (
  (status='draft' AND approved_by IS NULL AND approved_at IS NULL AND cancelled_at IS NULL) OR
  (status='approved' AND approved_by IS NOT NULL AND approved_at IS NOT NULL AND approved_by<>created_by AND cancelled_at IS NULL) OR
  (status='cancelled' AND approved_by IS NULL AND approved_at IS NULL AND cancelled_at IS NOT NULL)
 ),
 CONSTRAINT wallet_merchant_settlement_idempotency UNIQUE(created_by,idempotency_key)
);
CREATE INDEX IF NOT EXISTS wallet_merchant_settlement_batches_merchant_currency_created_idx
 ON wallet_merchant_settlement_batches(merchant_user_id,currency,created_at DESC,id DESC);
CREATE INDEX IF NOT EXISTS wallet_merchant_settlement_batches_status_created_idx
 ON wallet_merchant_settlement_batches(status,created_at DESC);

CREATE TABLE IF NOT EXISTS wallet_merchant_settlement_items (
 id TEXT PRIMARY KEY,
 batch_id TEXT NOT NULL REFERENCES wallet_merchant_settlement_batches(id),
 source_type TEXT NOT NULL CHECK (source_type IN ('purchase','refund')),
 source_id TEXT NOT NULL,
 source_reference TEXT NOT NULL CHECK (length(source_reference) BETWEEN 1 AND 160),
 gross_amount NUMERIC(78,0) NOT NULL CHECK (gross_amount > 0),
 fee_amount NUMERIC(78,0) NOT NULL CHECK (fee_amount >= 0),
 merchant_net_amount NUMERIC(78,0) NOT NULL CHECK (merchant_net_amount > 0),
 signed_net_amount NUMERIC(78,0) NOT NULL,
 amount_precision BIGINT NOT NULL CHECK (amount_precision > 0),
 currency VARCHAR(3) NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
 source_created_at TIMESTAMPTZ NOT NULL,
 allocation_status TEXT NOT NULL DEFAULT 'allocated' CHECK (allocation_status IN ('allocated','released')),
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 CONSTRAINT wallet_merchant_settlement_item_fee_balance CHECK (fee_amount+merchant_net_amount=gross_amount),
 CONSTRAINT wallet_merchant_settlement_item_signed_net CHECK (
  (source_type='purchase' AND signed_net_amount=merchant_net_amount) OR
  (source_type='refund' AND signed_net_amount=-merchant_net_amount)
 ),
 CONSTRAINT wallet_merchant_settlement_item_batch_source UNIQUE(batch_id,source_type,source_id)
);
CREATE UNIQUE INDEX IF NOT EXISTS wallet_merchant_settlement_active_source_uidx
 ON wallet_merchant_settlement_items(source_type,source_id) WHERE allocation_status='allocated';
CREATE INDEX IF NOT EXISTS wallet_merchant_settlement_items_batch_idx
 ON wallet_merchant_settlement_items(batch_id,source_created_at,id);

CREATE OR REPLACE FUNCTION guard_wallet_merchant_settlement_batch()
RETURNS trigger AS $$
DECLARE actor_role TEXT;
DECLARE actor_status TEXT;
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'merchant settlement batches cannot be deleted'; END IF;
 IF TG_OP='INSERT' THEN
  IF NEW.status<>'draft' OR NEW.approved_by IS NOT NULL OR NEW.approved_at IS NOT NULL OR NEW.cancelled_at IS NOT NULL THEN
   RAISE EXCEPTION 'merchant settlement batches must be created as drafts';
  END IF;
  SELECT role,status INTO actor_role,actor_status FROM wallet_users WHERE id=NEW.created_by;
  IF actor_role<>'admin' OR actor_status<>'active' THEN RAISE EXCEPTION 'settlement creator must be an active administrator'; END IF;
  RETURN NEW;
 END IF;
 IF NEW.id IS DISTINCT FROM OLD.id OR NEW.merchant_user_id IS DISTINCT FROM OLD.merchant_user_id
  OR NEW.currency IS DISTINCT FROM OLD.currency OR NEW.cutoff_at IS DISTINCT FROM OLD.cutoff_at
  OR NEW.amount_precision IS DISTINCT FROM OLD.amount_precision
  OR NEW.gross_purchase_amount IS DISTINCT FROM OLD.gross_purchase_amount OR NEW.purchase_fee_amount IS DISTINCT FROM OLD.purchase_fee_amount
  OR NEW.merchant_net_purchase_amount IS DISTINCT FROM OLD.merchant_net_purchase_amount
  OR NEW.gross_refund_amount IS DISTINCT FROM OLD.gross_refund_amount OR NEW.refund_fee_amount IS DISTINCT FROM OLD.refund_fee_amount
  OR NEW.merchant_net_refund_amount IS DISTINCT FROM OLD.merchant_net_refund_amount OR NEW.net_amount IS DISTINCT FROM OLD.net_amount
  OR NEW.idempotency_key IS DISTINCT FROM OLD.idempotency_key OR NEW.request_fingerprint IS DISTINCT FROM OLD.request_fingerprint
  OR NEW.created_by IS DISTINCT FROM OLD.created_by OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
  RAISE EXCEPTION 'merchant settlement financial details are immutable';
 END IF;
 IF NEW.status IS NOT DISTINCT FROM OLD.status THEN
  IF NEW.approved_by IS DISTINCT FROM OLD.approved_by OR NEW.approved_at IS DISTINCT FROM OLD.approved_at OR NEW.cancelled_at IS DISTINCT FROM OLD.cancelled_at THEN
   RAISE EXCEPTION 'merchant settlement approval metadata is immutable';
  END IF;
  RETURN NEW;
 END IF;
 IF OLD.status<>'draft' THEN RAISE EXCEPTION 'only draft merchant settlements can change state'; END IF;
 IF NEW.status='approved' THEN
  IF NEW.approved_by IS NULL OR NEW.approved_at IS NULL OR NEW.approved_by=NEW.created_by OR NEW.cancelled_at IS NOT NULL THEN
   RAISE EXCEPTION 'merchant settlement approval requires a different checker';
  END IF;
  SELECT role,status INTO actor_role,actor_status FROM wallet_users WHERE id=NEW.approved_by;
  IF actor_role<>'admin' OR actor_status<>'active' THEN RAISE EXCEPTION 'settlement checker must be an active administrator'; END IF;
 ELSIF NEW.status='cancelled' THEN
  IF NEW.cancelled_at IS NULL OR NEW.approved_by IS NOT NULL OR NEW.approved_at IS NOT NULL THEN
   RAISE EXCEPTION 'merchant settlement cancellation metadata is invalid';
  END IF;
 ELSE
  RAISE EXCEPTION 'invalid merchant settlement state transition';
 END IF;
 NEW.updated_at=now();
 RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS wallet_merchant_settlement_batch_guard_trigger ON wallet_merchant_settlement_batches;
CREATE TRIGGER wallet_merchant_settlement_batch_guard_trigger
 BEFORE INSERT OR UPDATE OR DELETE ON wallet_merchant_settlement_batches
 FOR EACH ROW EXECUTE FUNCTION guard_wallet_merchant_settlement_batch();

CREATE OR REPLACE FUNCTION guard_wallet_merchant_settlement_item()
RETURNS trigger AS $$
DECLARE batch_merchant TEXT;
DECLARE batch_currency TEXT;
DECLARE batch_precision BIGINT;
DECLARE batch_cutoff TIMESTAMPTZ;
DECLARE batch_status TEXT;
DECLARE source_merchant TEXT;
DECLARE source_reference TEXT;
DECLARE source_currency TEXT;
DECLARE source_precision BIGINT;
DECLARE source_gross NUMERIC(78,0);
DECLARE source_fee NUMERIC(78,0);
DECLARE source_net NUMERIC(78,0);
DECLARE source_status TEXT;
DECLARE source_created TIMESTAMPTZ;
BEGIN
 IF TG_OP='DELETE' THEN RAISE EXCEPTION 'merchant settlement items cannot be deleted'; END IF;
 IF TG_OP='UPDATE' THEN
  IF NEW.id IS DISTINCT FROM OLD.id OR NEW.batch_id IS DISTINCT FROM OLD.batch_id
   OR NEW.source_type IS DISTINCT FROM OLD.source_type OR NEW.source_id IS DISTINCT FROM OLD.source_id
   OR NEW.source_reference IS DISTINCT FROM OLD.source_reference OR NEW.gross_amount IS DISTINCT FROM OLD.gross_amount
   OR NEW.fee_amount IS DISTINCT FROM OLD.fee_amount OR NEW.merchant_net_amount IS DISTINCT FROM OLD.merchant_net_amount
   OR NEW.signed_net_amount IS DISTINCT FROM OLD.signed_net_amount OR NEW.amount_precision IS DISTINCT FROM OLD.amount_precision
   OR NEW.currency IS DISTINCT FROM OLD.currency OR NEW.source_created_at IS DISTINCT FROM OLD.source_created_at
   OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
   RAISE EXCEPTION 'merchant settlement item financial details are immutable';
  END IF;
  IF OLD.allocation_status<>'allocated' OR NEW.allocation_status<>'released' THEN
   RAISE EXCEPTION 'settlement item allocation can only be released once';
  END IF;
  SELECT status INTO batch_status FROM wallet_merchant_settlement_batches WHERE id=OLD.batch_id;
  IF batch_status<>'cancelled' THEN RAISE EXCEPTION 'items can only be released after draft cancellation'; END IF;
  RETURN NEW;
 END IF;
 IF NEW.allocation_status<>'allocated' THEN RAISE EXCEPTION 'new settlement items must be allocated'; END IF;
 SELECT merchant_user_id,currency,amount_precision,cutoff_at,status
  INTO batch_merchant,batch_currency,batch_precision,batch_cutoff,batch_status
  FROM wallet_merchant_settlement_batches WHERE id=NEW.batch_id FOR SHARE;
 IF batch_status<>'draft' THEN RAISE EXCEPTION 'items can only be added to draft settlements'; END IF;
 IF NEW.currency<>batch_currency OR NEW.amount_precision<>batch_precision OR NEW.source_created_at>batch_cutoff THEN
  RAISE EXCEPTION 'settlement item currency, precision, or cutoff does not match batch';
 END IF;
 IF NEW.source_type='purchase' THEN
  SELECT merchant_user_id,reference,currency,amount_precision,precise_amount,fee_amount,merchant_net_amount,status,created_at
   INTO source_merchant,source_reference,source_currency,source_precision,source_gross,source_fee,source_net,source_status,source_created
   FROM wallet_purchases WHERE id=NEW.source_id FOR SHARE;
 ELSE
  SELECT actor_user_id,reference,currency,amount_precision,precise_amount,fee_amount,merchant_net_amount,status,created_at
   INTO source_merchant,source_reference,source_currency,source_precision,source_gross,source_fee,source_net,source_status,source_created
   FROM wallet_purchase_refunds WHERE id=NEW.source_id FOR SHARE;
 END IF;
 IF NOT FOUND OR source_status<>'applied' OR source_merchant<>batch_merchant OR source_currency<>batch_currency
  OR source_precision<>batch_precision OR source_created>batch_cutoff OR source_reference<>NEW.source_reference
  OR source_gross<>NEW.gross_amount OR source_fee<>NEW.fee_amount OR source_net<>NEW.merchant_net_amount
  OR source_created<>NEW.source_created_at THEN
  RAISE EXCEPTION 'settlement item does not match an eligible applied source posting';
 END IF;
 RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS wallet_merchant_settlement_item_guard_trigger ON wallet_merchant_settlement_items;
CREATE TRIGGER wallet_merchant_settlement_item_guard_trigger
 BEFORE INSERT OR UPDATE OR DELETE ON wallet_merchant_settlement_items
 FOR EACH ROW EXECUTE FUNCTION guard_wallet_merchant_settlement_item();

CREATE OR REPLACE FUNCTION validate_wallet_merchant_settlement_batch_totals()
RETURNS trigger AS $$
DECLARE batch_id_value TEXT;
DECLARE batch_status TEXT;
DECLARE item_count BIGINT;
DECLARE gross_purchase NUMERIC(78,0);
DECLARE purchase_fee NUMERIC(78,0);
DECLARE purchase_net NUMERIC(78,0);
DECLARE gross_refund NUMERIC(78,0);
DECLARE refund_fee NUMERIC(78,0);
DECLARE refund_net NUMERIC(78,0);
DECLARE net_total NUMERIC(78,0);
DECLARE expected_gross_purchase NUMERIC(78,0);
DECLARE expected_purchase_fee NUMERIC(78,0);
DECLARE expected_purchase_net NUMERIC(78,0);
DECLARE expected_gross_refund NUMERIC(78,0);
DECLARE expected_refund_fee NUMERIC(78,0);
DECLARE expected_refund_net NUMERIC(78,0);
DECLARE expected_net_total NUMERIC(78,0);
BEGIN
 IF TG_TABLE_NAME='wallet_merchant_settlement_batches' THEN batch_id_value:=NEW.id;
 ELSE batch_id_value:=NEW.batch_id; END IF;
 SELECT status,gross_purchase_amount,purchase_fee_amount,merchant_net_purchase_amount,
  gross_refund_amount,refund_fee_amount,merchant_net_refund_amount,net_amount
  INTO batch_status,expected_gross_purchase,expected_purchase_fee,expected_purchase_net,
  expected_gross_refund,expected_refund_fee,expected_refund_net,expected_net_total
  FROM wallet_merchant_settlement_batches WHERE id=batch_id_value;
 IF NOT FOUND OR batch_status='cancelled' THEN RETURN NEW; END IF;
 SELECT count(*),
  COALESCE(sum(gross_amount) FILTER (WHERE source_type='purchase' AND allocation_status='allocated'),0),
  COALESCE(sum(fee_amount) FILTER (WHERE source_type='purchase' AND allocation_status='allocated'),0),
  COALESCE(sum(merchant_net_amount) FILTER (WHERE source_type='purchase' AND allocation_status='allocated'),0),
  COALESCE(sum(gross_amount) FILTER (WHERE source_type='refund' AND allocation_status='allocated'),0),
  COALESCE(sum(fee_amount) FILTER (WHERE source_type='refund' AND allocation_status='allocated'),0),
  COALESCE(sum(merchant_net_amount) FILTER (WHERE source_type='refund' AND allocation_status='allocated'),0)
 INTO item_count,gross_purchase,purchase_fee,purchase_net,gross_refund,refund_fee,refund_net
 FROM wallet_merchant_settlement_items WHERE batch_id=batch_id_value;
 net_total:=purchase_net-refund_net;
 IF item_count=0 OR gross_purchase<>expected_gross_purchase OR purchase_fee<>expected_purchase_fee
  OR purchase_net<>expected_purchase_net OR gross_refund<>expected_gross_refund
  OR refund_fee<>expected_refund_fee OR refund_net<>expected_refund_net
  OR net_total<>expected_net_total THEN
  RAISE EXCEPTION 'merchant settlement batch totals do not match allocated source items';
 END IF;
 RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS wallet_merchant_settlement_batch_totals_batch_trigger ON wallet_merchant_settlement_batches;
CREATE CONSTRAINT TRIGGER wallet_merchant_settlement_batch_totals_batch_trigger
 AFTER INSERT OR UPDATE ON wallet_merchant_settlement_batches
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION validate_wallet_merchant_settlement_batch_totals();
DROP TRIGGER IF EXISTS wallet_merchant_settlement_batch_totals_item_trigger ON wallet_merchant_settlement_items;
CREATE CONSTRAINT TRIGGER wallet_merchant_settlement_batch_totals_item_trigger
 AFTER INSERT OR UPDATE ON wallet_merchant_settlement_items
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION validate_wallet_merchant_settlement_batch_totals();

INSERT INTO wallet_permissions(permission_key,resource,action,description) VALUES
 ('admin.merchant_settlements.read','merchant_settlements','read','Read merchant settlement batches and items'),
 ('admin.merchant_settlements.manage','merchant_settlements','manage','Create and cancel merchant settlement drafts'),
 ('admin.merchant_settlements.approve','merchant_settlements','approve','Approve merchant settlement batches')
ON CONFLICT(permission_key) DO NOTHING;
INSERT INTO wallet_role_permissions(role_key,permission_key)
SELECT 'admin',permission_key FROM wallet_permissions
WHERE permission_key IN ('admin.merchant_settlements.read','admin.merchant_settlements.manage','admin.merchant_settlements.approve')
ON CONFLICT(role_key,permission_key) DO NOTHING;
