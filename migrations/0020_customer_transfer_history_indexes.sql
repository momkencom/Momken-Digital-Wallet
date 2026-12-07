CREATE INDEX IF NOT EXISTS wallet_transfers_source_history_idx
    ON wallet_transfers (source_wallet_id, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS wallet_transfers_destination_history_idx
    ON wallet_transfers (destination_wallet_id, created_at DESC, id DESC);
