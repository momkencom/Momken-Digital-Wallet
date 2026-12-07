CREATE TABLE IF NOT EXISTS wallet_recipient_lookup_attempts (
    id BIGSERIAL PRIMARY KEY,
    actor_user_id TEXT NOT NULL REFERENCES wallet_users(id),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS wallet_recipient_lookup_attempts_actor_time_idx
    ON wallet_recipient_lookup_attempts (actor_user_id, created_at DESC);
