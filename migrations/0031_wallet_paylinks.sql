CREATE TABLE IF NOT EXISTS wallet_paylinks (
    id TEXT PRIMARY KEY,
    owner_user_id TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE RESTRICT,
    title VARCHAR(80) NOT NULL,
    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    currency VARCHAR(3) NOT NULL CHECK (currency IN ('YER','SAR','USD')),
    description VARCHAR(500) NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'unpaid' CHECK (status IN ('unpaid','paid','cancelled','expired')),
    demo BOOLEAN NOT NULL DEFAULT TRUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS wallet_paylinks_owner_created_idx ON wallet_paylinks(owner_user_id,created_at DESC,id DESC);
