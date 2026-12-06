CREATE TABLE IF NOT EXISTS wallet_reconciliation_notification_recipients (
    id TEXT PRIMARY KEY,
    channel TEXT NOT NULL CHECK (channel IN ('whatsapp','email','webhook')),
    address TEXT NOT NULL,
    minimum_severity TEXT NOT NULL CHECK (minimum_severity IN ('critical','high','medium')),
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    created_by TEXT NOT NULL REFERENCES wallet_users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    disabled_by TEXT REFERENCES wallet_users(id),
    disabled_at TIMESTAMPTZ,
    UNIQUE(channel,address),
    CHECK ((enabled AND disabled_by IS NULL AND disabled_at IS NULL) OR (NOT enabled AND disabled_by IS NOT NULL AND disabled_at IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS wallet_reconciliation_notification_recipients_enabled_idx
    ON wallet_reconciliation_notification_recipients(channel,minimum_severity) WHERE enabled;

CREATE TABLE IF NOT EXISTS wallet_reconciliation_notification_outbox (
    id TEXT PRIMARY KEY,
    alert_id TEXT NOT NULL REFERENCES wallet_reconciliation_alerts(id),
    recipient_id TEXT NOT NULL REFERENCES wallet_reconciliation_notification_recipients(id),
    channel TEXT NOT NULL CHECK (channel IN ('whatsapp','email','webhook')),
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','processing','sent','failed','dead_letter')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_until TIMESTAMPTZ,
    provider_message_id TEXT,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(alert_id,recipient_id),
    CHECK ((status='processing' AND lease_until IS NOT NULL) OR (status<>'processing' AND lease_until IS NULL))
);
CREATE INDEX IF NOT EXISTS wallet_reconciliation_notification_outbox_due_idx
    ON wallet_reconciliation_notification_outbox(next_attempt_at,created_at)
    WHERE status IN ('pending','failed','processing');

CREATE TABLE IF NOT EXISTS wallet_reconciliation_notification_attempts (
    id BIGSERIAL PRIMARY KEY,
    delivery_id TEXT NOT NULL REFERENCES wallet_reconciliation_notification_outbox(id),
    attempt_number INTEGER NOT NULL CHECK (attempt_number > 0),
    outcome TEXT NOT NULL CHECK (outcome IN ('accepted','retryable_failure','permanent_failure')),
    provider_message_id TEXT,
    error_code TEXT NOT NULL DEFAULT '',
    occurred_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(delivery_id,attempt_number)
);
CREATE INDEX IF NOT EXISTS wallet_reconciliation_notification_attempts_delivery_idx
    ON wallet_reconciliation_notification_attempts(delivery_id,attempt_number DESC);

DROP TRIGGER IF EXISTS wallet_reconciliation_notification_attempts_immutable ON wallet_reconciliation_notification_attempts;
CREATE TRIGGER wallet_reconciliation_notification_attempts_immutable
    BEFORE UPDATE OR DELETE ON wallet_reconciliation_notification_attempts
    FOR EACH ROW EXECUTE FUNCTION wallet_reconciliation_reject_mutation();
