ALTER TABLE wallet_reconciliation_findings
    ADD COLUMN IF NOT EXISTS currency TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS status TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS wallet_reconciliation_findings_dimensions_idx
    ON wallet_reconciliation_findings(run_id, currency, finding, status);
