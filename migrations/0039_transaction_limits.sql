CREATE TABLE IF NOT EXISTS wallet_transaction_limit_policies (
    currency VARCHAR(3) NOT NULL CHECK (currency IN ('YER','SAR','USD')),
    actor_role TEXT NOT NULL CHECK (actor_role IN ('customer','merchant')),
    operation_type TEXT NOT NULL CHECK (operation_type IN ('wallet_transfer','merchant_purchase','merchant_refund')),
    version BIGINT NOT NULL CHECK (version > 0),
    enabled BOOLEAN NOT NULL DEFAULT TRUE,
    max_transaction_amount NUMERIC(78,0) NOT NULL CHECK (max_transaction_amount > 0),
    daily_amount_limit NUMERIC(78,0) NOT NULL CHECK (daily_amount_limit >= max_transaction_amount),
    daily_transaction_limit BIGINT NOT NULL CHECK (daily_transaction_limit > 0),
    monthly_amount_limit NUMERIC(78,0) NOT NULL CHECK (monthly_amount_limit >= daily_amount_limit),
    monthly_transaction_limit BIGINT NOT NULL CHECK (monthly_transaction_limit >= daily_transaction_limit),
    status TEXT NOT NULL DEFAULT 'draft' CHECK (status IN ('draft','approved','retired')),
    created_by TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE RESTRICT,
    approved_by TEXT REFERENCES wallet_users(id) ON DELETE RESTRICT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    approved_at TIMESTAMPTZ,
    effective_from TIMESTAMPTZ,
    effective_to TIMESTAMPTZ,
    PRIMARY KEY(currency,actor_role,operation_type,version),
    CHECK (
        (operation_type='wallet_transfer' AND actor_role IN ('customer','merchant')) OR
        (operation_type='merchant_purchase' AND actor_role='customer') OR
        (operation_type='merchant_refund' AND actor_role='merchant')
    ),
    CHECK (
        (status='draft' AND approved_by IS NULL AND approved_at IS NULL AND effective_from IS NULL AND effective_to IS NULL) OR
        (status='approved' AND approved_by IS NOT NULL AND approved_at IS NOT NULL AND effective_from IS NOT NULL AND effective_to IS NULL) OR
        (status='retired' AND approved_by IS NOT NULL AND approved_at IS NOT NULL AND effective_from IS NOT NULL AND effective_to IS NOT NULL)
    )
);
CREATE UNIQUE INDEX IF NOT EXISTS wallet_transaction_limit_one_active_idx
    ON wallet_transaction_limit_policies(currency,actor_role,operation_type)
    WHERE status='approved';
CREATE INDEX IF NOT EXISTS wallet_transaction_limit_policy_history_idx
    ON wallet_transaction_limit_policies(currency,actor_role,operation_type,version DESC);

CREATE OR REPLACE FUNCTION protect_wallet_transaction_limit_policy()
RETURNS trigger AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'transaction limit policies cannot be deleted';
    END IF;
    IF NEW.currency IS DISTINCT FROM OLD.currency
       OR NEW.actor_role IS DISTINCT FROM OLD.actor_role
       OR NEW.operation_type IS DISTINCT FROM OLD.operation_type
       OR NEW.version IS DISTINCT FROM OLD.version
       OR NEW.enabled IS DISTINCT FROM OLD.enabled
       OR NEW.max_transaction_amount IS DISTINCT FROM OLD.max_transaction_amount
       OR NEW.daily_amount_limit IS DISTINCT FROM OLD.daily_amount_limit
       OR NEW.daily_transaction_limit IS DISTINCT FROM OLD.daily_transaction_limit
       OR NEW.monthly_amount_limit IS DISTINCT FROM OLD.monthly_amount_limit
       OR NEW.monthly_transaction_limit IS DISTINCT FROM OLD.monthly_transaction_limit
       OR NEW.created_by IS DISTINCT FROM OLD.created_by
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'transaction limit policy terms are immutable';
    END IF;
    IF OLD.status='draft' AND NEW.status='approved'
       AND NEW.approved_by IS NOT NULL AND NEW.approved_by <> NEW.created_by AND NEW.approved_at IS NOT NULL AND NEW.effective_from IS NOT NULL AND NEW.effective_to IS NULL THEN
        RETURN NEW;
    END IF;
    IF OLD.status='approved' AND NEW.status='retired'
       AND NEW.approved_by IS NOT DISTINCT FROM OLD.approved_by
       AND NEW.approved_at IS NOT DISTINCT FROM OLD.approved_at
       AND NEW.effective_from IS NOT DISTINCT FROM OLD.effective_from
       AND NEW.effective_to IS NOT NULL THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'invalid transaction limit policy transition';
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS wallet_transaction_limit_policy_immutable_trigger ON wallet_transaction_limit_policies;
CREATE TRIGGER wallet_transaction_limit_policy_immutable_trigger
    BEFORE UPDATE OR DELETE ON wallet_transaction_limit_policies
    FOR EACH ROW EXECUTE FUNCTION protect_wallet_transaction_limit_policy();

CREATE TABLE IF NOT EXISTS wallet_transaction_limit_reservations (
    id TEXT PRIMARY KEY,
    operation_id TEXT NOT NULL,
    actor_user_id TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE RESTRICT,
    actor_role TEXT NOT NULL CHECK (actor_role IN ('customer','merchant')),
    operation_type TEXT NOT NULL CHECK (operation_type IN ('wallet_transfer','merchant_purchase','merchant_refund')),
    currency VARCHAR(3) NOT NULL CHECK (currency IN ('YER','SAR','USD')),
    precise_amount NUMERIC(78,0) NOT NULL CHECK (precise_amount > 0),
    policy_version BIGINT NOT NULL CHECK (policy_version > 0),
    status TEXT NOT NULL DEFAULT 'reserved' CHECK (status IN ('reserved','applied','released')),
    reserved_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(operation_id),
    FOREIGN KEY(currency,actor_role,operation_type,policy_version)
        REFERENCES wallet_transaction_limit_policies(currency,actor_role,operation_type,version),
    CHECK (
        (operation_type='wallet_transfer' AND actor_role IN ('customer','merchant')) OR
        (operation_type='merchant_purchase' AND actor_role='customer') OR
        (operation_type='merchant_refund' AND actor_role='merchant')
    )
);
CREATE INDEX IF NOT EXISTS wallet_transaction_limit_reservations_velocity_idx
    ON wallet_transaction_limit_reservations(actor_user_id,actor_role,operation_type,currency,reserved_at)
    WHERE status IN ('reserved','applied');
CREATE INDEX IF NOT EXISTS wallet_transaction_limit_reservations_operation_idx
    ON wallet_transaction_limit_reservations(operation_id,operation_type);

CREATE OR REPLACE FUNCTION protect_wallet_transaction_limit_reservation()
RETURNS trigger AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'transaction limit reservations cannot be deleted';
    END IF;
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.operation_id IS DISTINCT FROM OLD.operation_id
       OR NEW.actor_user_id IS DISTINCT FROM OLD.actor_user_id
       OR NEW.actor_role IS DISTINCT FROM OLD.actor_role
       OR NEW.operation_type IS DISTINCT FROM OLD.operation_type
       OR NEW.currency IS DISTINCT FROM OLD.currency
       OR NEW.precise_amount IS DISTINCT FROM OLD.precise_amount
       OR NEW.policy_version IS DISTINCT FROM OLD.policy_version
       OR NEW.reserved_at IS DISTINCT FROM OLD.reserved_at
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'transaction limit reservation terms are immutable';
    END IF;
    IF NEW.status IS DISTINCT FROM OLD.status AND NOT (OLD.status='reserved' AND NEW.status IN ('applied','released')) THEN
        RAISE EXCEPTION 'invalid transaction limit reservation transition';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS wallet_transaction_limit_reservation_immutable_trigger ON wallet_transaction_limit_reservations;
CREATE TRIGGER wallet_transaction_limit_reservation_immutable_trigger
    BEFORE UPDATE OR DELETE ON wallet_transaction_limit_reservations
    FOR EACH ROW EXECUTE FUNCTION protect_wallet_transaction_limit_reservation();

INSERT INTO wallet_permissions(permission_key,resource,action,description) VALUES
 ('admin.transaction_limits.read','transaction_limits','read','View transaction limit policy versions and reservations'),
 ('admin.transaction_limits.manage','transaction_limits','manage','Create and approve transaction limit policies')
ON CONFLICT(permission_key) DO UPDATE SET resource=EXCLUDED.resource,action=EXCLUDED.action,description=EXCLUDED.description;
INSERT INTO wallet_role_permissions(role_key,permission_key)
SELECT 'admin',permission_key FROM wallet_permissions
WHERE permission_key IN ('admin.transaction_limits.read','admin.transaction_limits.manage')
ON CONFLICT(role_key,permission_key) DO NOTHING;
