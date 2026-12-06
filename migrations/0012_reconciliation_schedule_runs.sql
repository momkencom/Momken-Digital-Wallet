CREATE TABLE IF NOT EXISTS wallet_reconciliation_schedule_runs (
    report_date DATE PRIMARY KEY,
    status TEXT NOT NULL CHECK (status IN ('running','completed','failed')),
    attempts INTEGER NOT NULL DEFAULT 1 CHECK (attempts > 0),
    lease_until TIMESTAMPTZ,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    run_id TEXT REFERENCES wallet_reconciliation_runs(id),
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((status = 'completed' AND run_id IS NOT NULL AND lease_until IS NULL) OR status <> 'completed')
);
CREATE INDEX IF NOT EXISTS wallet_reconciliation_schedule_status_idx
    ON wallet_reconciliation_schedule_runs(status, lease_until);
