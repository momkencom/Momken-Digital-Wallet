CREATE TABLE IF NOT EXISTS wallet_paylink_events (
    id BIGSERIAL PRIMARY KEY,
    paylink_id TEXT NOT NULL REFERENCES wallet_paylinks(id) ON DELETE CASCADE,
    event_type TEXT NOT NULL CHECK (event_type IN ('created', 'shared', 'sandbox_paid', 'cancelled', 'expired')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS wallet_paylink_events_timeline_idx
    ON wallet_paylink_events(paylink_id, created_at ASC, id ASC);
