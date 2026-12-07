-- Store safe before/after references for RBAC changes in the existing append-only audit stream.
ALTER TABLE wallet_security_audit
    ADD COLUMN IF NOT EXISTS details JSONB NOT NULL DEFAULT '{}'::jsonb;
