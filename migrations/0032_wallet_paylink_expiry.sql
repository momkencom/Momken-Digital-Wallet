ALTER TABLE wallet_paylinks ADD COLUMN IF NOT EXISTS expires_at TIMESTAMPTZ;
UPDATE wallet_paylinks SET expires_at = created_at + INTERVAL '24 hours' WHERE expires_at IS NULL;
ALTER TABLE wallet_paylinks ALTER COLUMN expires_at SET NOT NULL;
CREATE INDEX IF NOT EXISTS wallet_paylinks_expiry_idx ON wallet_paylinks(expires_at) WHERE status = 'unpaid';

DO $$ BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_constraint WHERE conname = 'wallet_paylinks_demo_only') THEN
        ALTER TABLE wallet_paylinks ADD CONSTRAINT wallet_paylinks_demo_only CHECK (demo IS TRUE);
    END IF;
END $$;
