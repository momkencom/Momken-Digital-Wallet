CREATE TABLE IF NOT EXISTS wallet_reconciliation_runs (
    id TEXT PRIMARY KEY,
    created_by TEXT NOT NULL REFERENCES wallet_users(id),
    created_at TIMESTAMPTZ NOT NULL,
    complete BOOLEAN NOT NULL DEFAULT FALSE,
    application_record_count INTEGER NOT NULL CHECK (application_record_count >= 0),
    ledger_record_count INTEGER NOT NULL CHECK (ledger_record_count >= 0),
    scope TEXT NOT NULL,
    completeness_note TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS wallet_reconciliation_runs_created_idx
    ON wallet_reconciliation_runs(created_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS wallet_reconciliation_findings (
    run_id TEXT NOT NULL REFERENCES wallet_reconciliation_runs(id),
    reference TEXT NOT NULL,
    finding TEXT NOT NULL,
    PRIMARY KEY(run_id, reference, finding)
);

CREATE OR REPLACE FUNCTION wallet_reconciliation_reject_mutation()
RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'reconciliation history is append-only';
END;
$$;

DROP TRIGGER IF EXISTS wallet_reconciliation_runs_immutable ON wallet_reconciliation_runs;
CREATE TRIGGER wallet_reconciliation_runs_immutable
    BEFORE UPDATE OR DELETE ON wallet_reconciliation_runs
    FOR EACH ROW EXECUTE FUNCTION wallet_reconciliation_reject_mutation();
DROP TRIGGER IF EXISTS wallet_reconciliation_findings_immutable ON wallet_reconciliation_findings;
CREATE TRIGGER wallet_reconciliation_findings_immutable
    BEFORE UPDATE OR DELETE ON wallet_reconciliation_findings
    FOR EACH ROW EXECUTE FUNCTION wallet_reconciliation_reject_mutation();
