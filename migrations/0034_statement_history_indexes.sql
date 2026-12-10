-- Keep customer and merchant statement scans bounded as posting history grows.
CREATE INDEX IF NOT EXISTS wallet_purchases_source_history_idx
    ON wallet_purchases(source_wallet_id, created_at DESC, id DESC)
    WHERE status = 'applied';

CREATE INDEX IF NOT EXISTS wallet_purchases_destination_history_idx
    ON wallet_purchases(destination_balance_id, created_at DESC, id DESC)
    WHERE status = 'applied';

CREATE INDEX IF NOT EXISTS wallet_synthetic_fundings_wallet_history_idx
    ON wallet_synthetic_fundings(wallet_id, created_at DESC, id DESC)
    WHERE status = 'applied';
