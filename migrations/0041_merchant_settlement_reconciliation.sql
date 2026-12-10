CREATE TABLE IF NOT EXISTS wallet_merchant_settlement_reconciliation_runs (
    id TEXT PRIMARY KEY,
    batch_id TEXT NOT NULL REFERENCES wallet_merchant_settlement_batches(id) ON DELETE RESTRICT,
    status TEXT NOT NULL CHECK (status IN ('matched','exception','unknown')),
    total_items INTEGER NOT NULL CHECK (total_items > 0),
    matched_items INTEGER NOT NULL CHECK (matched_items >= 0),
    exception_items INTEGER NOT NULL CHECK (exception_items >= 0),
    unknown_items INTEGER NOT NULL CHECK (unknown_items >= 0),
    created_by TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE RESTRICT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT wallet_merchant_settlement_reconciliation_counts CHECK (
        matched_items + exception_items + unknown_items = total_items
    ),
    CONSTRAINT wallet_merchant_settlement_reconciliation_status CHECK (
        (status='matched' AND matched_items=total_items AND exception_items=0 AND unknown_items=0) OR
        (status='exception' AND exception_items>0) OR
        (status='unknown' AND exception_items=0 AND unknown_items>0)
    )
);
CREATE INDEX IF NOT EXISTS wallet_merchant_settlement_reconciliation_runs_batch_idx
    ON wallet_merchant_settlement_reconciliation_runs(batch_id,created_at DESC,id DESC);

CREATE TABLE IF NOT EXISTS wallet_merchant_settlement_reconciliation_items (
    id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES wallet_merchant_settlement_reconciliation_runs(id) ON DELETE RESTRICT,
    settlement_item_id TEXT NOT NULL REFERENCES wallet_merchant_settlement_items(id) ON DELETE RESTRICT,
    source_type TEXT NOT NULL CHECK (source_type IN ('purchase','refund')),
    source_id TEXT NOT NULL,
    source_reference TEXT NOT NULL CHECK (length(source_reference) BETWEEN 1 AND 160),
    status TEXT NOT NULL CHECK (status IN ('matched','missing','mismatch','unknown')),
    reason_code TEXT NOT NULL DEFAULT '',
    ledger_transaction_id TEXT NOT NULL DEFAULT '',
    checked_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT wallet_merchant_settlement_reconciliation_reason CHECK (
        (status='matched' AND reason_code='') OR (status<>'matched' AND length(reason_code)>0)
    ),
    UNIQUE(run_id,settlement_item_id)
);
CREATE INDEX IF NOT EXISTS wallet_merchant_settlement_reconciliation_items_run_idx
    ON wallet_merchant_settlement_reconciliation_items(run_id,status,source_type,source_id);

CREATE OR REPLACE FUNCTION prevent_wallet_merchant_settlement_reconciliation_mutation()
RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'merchant settlement reconciliation evidence is append-only';
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS wallet_merchant_settlement_reconciliation_runs_immutable_trigge
    ON wallet_merchant_settlement_reconciliation_runs;
DROP TRIGGER IF EXISTS wallet_msr_runs_immutable ON wallet_merchant_settlement_reconciliation_runs;
CREATE TRIGGER wallet_msr_runs_immutable
    BEFORE UPDATE OR DELETE ON wallet_merchant_settlement_reconciliation_runs
    FOR EACH ROW EXECUTE FUNCTION prevent_wallet_merchant_settlement_reconciliation_mutation();
DROP TRIGGER IF EXISTS wallet_merchant_settlement_reconciliation_items_immutable_trigg
    ON wallet_merchant_settlement_reconciliation_items;
DROP TRIGGER IF EXISTS wallet_msr_items_immutable ON wallet_merchant_settlement_reconciliation_items;
CREATE TRIGGER wallet_msr_items_immutable
    BEFORE UPDATE OR DELETE ON wallet_merchant_settlement_reconciliation_items
    FOR EACH ROW EXECUTE FUNCTION prevent_wallet_merchant_settlement_reconciliation_mutation();

INSERT INTO wallet_permissions(permission_key,resource,action,description) VALUES
 ('admin.merchant_settlements.reconcile','merchant_settlements','reconcile','Reconcile approved merchant settlement batches against Blnk ledger evidence')
ON CONFLICT(permission_key) DO UPDATE SET resource=EXCLUDED.resource,action=EXCLUDED.action,description=EXCLUDED.description;
INSERT INTO wallet_role_permissions(role_key,permission_key)
SELECT 'admin',permission_key FROM wallet_permissions WHERE permission_key='admin.merchant_settlements.reconcile'
ON CONFLICT(role_key,permission_key) DO NOTHING;

CREATE OR REPLACE FUNCTION guard_wallet_merchant_settlement_reconciliation_run()
RETURNS trigger AS $$
DECLARE batch_status TEXT;
DECLARE actor_role TEXT;
DECLARE actor_status TEXT;
BEGIN
    SELECT status INTO batch_status FROM wallet_merchant_settlement_batches WHERE id=NEW.batch_id;
    IF batch_status IS DISTINCT FROM 'approved' THEN
        RAISE EXCEPTION 'only approved merchant settlement batches can be reconciled';
    END IF;
    SELECT role,status INTO actor_role,actor_status FROM wallet_users WHERE id=NEW.created_by;
    IF actor_role IS DISTINCT FROM 'admin' OR actor_status IS DISTINCT FROM 'active' THEN
        RAISE EXCEPTION 'settlement reconciliation actor must be an active administrator';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS wallet_merchant_settlement_reconciliation_run_guard_trigger
    ON wallet_merchant_settlement_reconciliation_runs;
DROP TRIGGER IF EXISTS wallet_msr_run_guard ON wallet_merchant_settlement_reconciliation_runs;
CREATE TRIGGER wallet_msr_run_guard
    BEFORE INSERT ON wallet_merchant_settlement_reconciliation_runs
    FOR EACH ROW EXECUTE FUNCTION guard_wallet_merchant_settlement_reconciliation_run();

CREATE OR REPLACE FUNCTION guard_wallet_merchant_settlement_reconciliation_item()
RETURNS trigger AS $$
DECLARE batch_id_value TEXT;
DECLARE source_type_value TEXT;
DECLARE source_id_value TEXT;
DECLARE source_reference_value TEXT;
DECLARE allocation_status_value TEXT;
BEGIN
    SELECT batch_id INTO batch_id_value
      FROM wallet_merchant_settlement_reconciliation_runs WHERE id=NEW.run_id;
    SELECT source_type,source_id,source_reference,allocation_status
      INTO source_type_value,source_id_value,source_reference_value,allocation_status_value
      FROM wallet_merchant_settlement_items WHERE id=NEW.settlement_item_id AND batch_id=batch_id_value;
    IF NOT FOUND OR allocation_status_value<>'allocated'
       OR NEW.source_type IS DISTINCT FROM source_type_value
       OR NEW.source_id IS DISTINCT FROM source_id_value
       OR NEW.source_reference IS DISTINCT FROM source_reference_value THEN
        RAISE EXCEPTION 'reconciliation finding must reference its allocated source item in the same batch';
    END IF;
    IF NEW.status='matched' AND NEW.ledger_transaction_id='' THEN
        RAISE EXCEPTION 'matched reconciliation finding requires a ledger transaction ID';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS wallet_merchant_settlement_reconciliation_item_guard_trigger
    ON wallet_merchant_settlement_reconciliation_items;
DROP TRIGGER IF EXISTS wallet_msr_item_guard ON wallet_merchant_settlement_reconciliation_items;
CREATE TRIGGER wallet_msr_item_guard
    BEFORE INSERT ON wallet_merchant_settlement_reconciliation_items
    FOR EACH ROW EXECUTE FUNCTION guard_wallet_merchant_settlement_reconciliation_item();

CREATE OR REPLACE FUNCTION validate_wallet_merchant_settlement_reconciliation_completeness()
RETURNS trigger AS $$
DECLARE run_id_value TEXT;
DECLARE batch_id_value TEXT;
DECLARE expected_total INTEGER;
DECLARE expected_matched INTEGER;
DECLARE expected_exception INTEGER;
DECLARE expected_unknown INTEGER;
DECLARE actual_total INTEGER;
DECLARE actual_matched INTEGER;
DECLARE actual_exception INTEGER;
DECLARE actual_unknown INTEGER;
DECLARE allocated_total INTEGER;
BEGIN
    IF TG_TABLE_NAME='wallet_merchant_settlement_reconciliation_runs' THEN
        run_id_value:=NEW.id;
    ELSE
        run_id_value:=NEW.run_id;
    END IF;
    SELECT batch_id,total_items,matched_items,exception_items,unknown_items
      INTO batch_id_value,expected_total,expected_matched,expected_exception,expected_unknown
      FROM wallet_merchant_settlement_reconciliation_runs WHERE id=run_id_value;
    IF NOT FOUND THEN RETURN NEW; END IF;
    SELECT count(*),
      count(*) FILTER (WHERE status='matched'),
      count(*) FILTER (WHERE status IN ('missing','mismatch')),
      count(*) FILTER (WHERE status='unknown')
      INTO actual_total,actual_matched,actual_exception,actual_unknown
      FROM wallet_merchant_settlement_reconciliation_items WHERE run_id=run_id_value;
    SELECT count(*) INTO allocated_total FROM wallet_merchant_settlement_items
      WHERE batch_id=batch_id_value AND allocation_status='allocated';
    IF actual_total<>expected_total OR actual_matched<>expected_matched
       OR actual_exception<>expected_exception OR actual_unknown<>expected_unknown
       OR allocated_total<>expected_total THEN
        RAISE EXCEPTION 'settlement reconciliation run must contain one result for every allocated source item';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS wallet_merchant_settlement_reconciliation_run_complete_trigger
    ON wallet_merchant_settlement_reconciliation_runs;
DROP TRIGGER IF EXISTS wallet_msr_run_complete ON wallet_merchant_settlement_reconciliation_runs;
CREATE CONSTRAINT TRIGGER wallet_msr_run_complete
    AFTER INSERT ON wallet_merchant_settlement_reconciliation_runs
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
    EXECUTE FUNCTION validate_wallet_merchant_settlement_reconciliation_completeness();
DROP TRIGGER IF EXISTS wallet_merchant_settlement_reconciliation_items_complete_trigge
    ON wallet_merchant_settlement_reconciliation_items;
DROP TRIGGER IF EXISTS wallet_msr_items_complete ON wallet_merchant_settlement_reconciliation_items;
CREATE CONSTRAINT TRIGGER wallet_msr_items_complete
    AFTER INSERT ON wallet_merchant_settlement_reconciliation_items
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW
    EXECUTE FUNCTION validate_wallet_merchant_settlement_reconciliation_completeness();

DROP TRIGGER IF EXISTS wallet_msr_runs_no_truncate ON wallet_merchant_settlement_reconciliation_runs;
CREATE TRIGGER wallet_msr_runs_no_truncate
    BEFORE TRUNCATE ON wallet_merchant_settlement_reconciliation_runs
    FOR EACH STATEMENT EXECUTE FUNCTION prevent_wallet_merchant_settlement_reconciliation_mutation();
DROP TRIGGER IF EXISTS wallet_msr_items_no_truncate ON wallet_merchant_settlement_reconciliation_items;
CREATE TRIGGER wallet_msr_items_no_truncate
    BEFORE TRUNCATE ON wallet_merchant_settlement_reconciliation_items
    FOR EACH STATEMENT EXECUTE FUNCTION prevent_wallet_merchant_settlement_reconciliation_mutation();
