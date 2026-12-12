-- Generic domain-event outbox. Kept separate from the reconciliation notification queue.
CREATE TABLE IF NOT EXISTS wallet_event_outbox (
    event_id TEXT PRIMARY KEY,
    event_type TEXT NOT NULL CHECK (length(event_type) BETWEEN 1 AND 160),
    schema_version INTEGER NOT NULL CHECK (schema_version > 0),
    occurred_at TIMESTAMPTZ NOT NULL,
    producer TEXT NOT NULL CHECK (length(producer) BETWEEN 1 AND 80),
    aggregate_type TEXT NOT NULL CHECK (length(aggregate_type) BETWEEN 1 AND 80),
    aggregate_id TEXT NOT NULL CHECK (length(aggregate_id) BETWEEN 1 AND 160),
    aggregate_version BIGINT NOT NULL CHECK (aggregate_version > 0),
    correlation_id TEXT NOT NULL CHECK (length(correlation_id) BETWEEN 1 AND 160),
    causation_id TEXT,
    payload JSONB NOT NULL CHECK (jsonb_typeof(payload) = 'object'),
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb CHECK (jsonb_typeof(metadata) = 'object'),
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','processing','published','dead_letter')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_until TIMESTAMPTZ,
    published_at TIMESTAMPTZ,
    last_error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT wallet_event_outbox_lease_state CHECK (
        (status = 'processing' AND lease_until IS NOT NULL)
        OR (status <> 'processing' AND lease_until IS NULL)
    ),
    CONSTRAINT wallet_event_outbox_published_state CHECK (
        (status = 'published' AND published_at IS NOT NULL)
        OR (status <> 'published' AND published_at IS NULL)
    ),
    CONSTRAINT wallet_event_outbox_aggregate_version_unique
        UNIQUE (producer, aggregate_type, aggregate_id, aggregate_version)
);
CREATE INDEX IF NOT EXISTS wallet_event_outbox_due_idx
    ON wallet_event_outbox(next_attempt_at, created_at, event_id)
    WHERE status IN ('pending','processing');
CREATE INDEX IF NOT EXISTS wallet_event_outbox_aggregate_idx
    ON wallet_event_outbox(producer, aggregate_type, aggregate_id, aggregate_version);

-- Existing paylinks start at version one; each committed state transition advances it.
ALTER TABLE wallet_paylinks
    ADD COLUMN IF NOT EXISTS aggregate_version BIGINT NOT NULL DEFAULT 1
    CHECK (aggregate_version > 0);
