CREATE TABLE IF NOT EXISTS wallet_reconciliation_alerts (
    id TEXT PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES wallet_reconciliation_runs(id),
    reference TEXT NOT NULL DEFAULT '',
    finding TEXT NOT NULL,
    currency TEXT NOT NULL DEFAULT '',
    application_status TEXT NOT NULL DEFAULT '',
    severity TEXT NOT NULL CHECK (severity IN ('critical','high','medium')),
    state TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open','acknowledged')),
    delivery_status TEXT NOT NULL DEFAULT 'not_configured' CHECK (delivery_status IN ('not_configured','pending','sent','failed')),
    created_at TIMESTAMPTZ NOT NULL,
    acknowledged_by TEXT REFERENCES wallet_users(id),
    acknowledged_at TIMESTAMPTZ,
    UNIQUE(run_id, reference, finding),
    CHECK ((state='open' AND acknowledged_by IS NULL AND acknowledged_at IS NULL) OR (state='acknowledged' AND acknowledged_by IS NOT NULL AND acknowledged_at IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS wallet_reconciliation_alerts_queue_idx
    ON wallet_reconciliation_alerts(state, severity, created_at DESC);
CREATE INDEX IF NOT EXISTS wallet_reconciliation_alerts_run_idx
    ON wallet_reconciliation_alerts(run_id);
