CREATE TABLE IF NOT EXISTS wallet_kyc_cases (
    id TEXT PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE RESTRICT,
    document_type TEXT NOT NULL CHECK (document_type IN ('national_id','passport','residence_permit')),
    issuing_country CHAR(2) NOT NULL CHECK (issuing_country ~ '^[A-Z]{2}$'),
    document_expiry_date DATE,
    document_last4 CHAR(4) NOT NULL CHECK (document_last4 ~ '^[A-Z0-9]{4}$'),
    document_fingerprint CHAR(64) NOT NULL CHECK (document_fingerprint ~ '^[0-9a-f]{64}$'),
    profile_ciphertext BYTEA NOT NULL CHECK (octet_length(profile_ciphertext) > 28),
    profile_key_version SMALLINT NOT NULL DEFAULT 1 CHECK (profile_key_version = 1),
    consent_version TEXT NOT NULL CHECK (consent_version = 'kyc-cdd-v1'),
    consented_at TIMESTAMPTZ NOT NULL,
    status TEXT NOT NULL DEFAULT 'submitted'
        CHECK (status IN ('submitted','approved_pending_checker','verified','rejected','needs_update')),
    evidence_reference TEXT NOT NULL DEFAULT '',
    evidence_sha256 TEXT NOT NULL DEFAULT '',
    reason_code TEXT NOT NULL DEFAULT '',
    risk_tier TEXT NOT NULL DEFAULT '',
    reviewed_by TEXT REFERENCES wallet_users(id) ON DELETE RESTRICT,
    reviewed_at TIMESTAMPTZ,
    approved_by TEXT REFERENCES wallet_users(id) ON DELETE RESTRICT,
    approved_at TIMESTAMPTZ,
    submitted_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (evidence_reference = '' OR evidence_reference ~ '^vault-[A-Za-z0-9_-]{12,120}$'),
    CHECK (evidence_sha256 = '' OR evidence_sha256 ~ '^[0-9a-f]{64}$'),
    CHECK (reason_code = '' OR reason_code IN (
        'document_verified','document_mismatch','document_expired',
        'evidence_unreadable','duplicate_identity','manual_review_required','other'
    )),
    CHECK (risk_tier = '' OR risk_tier IN ('low','medium','high')),
    CHECK (
        (status='submitted' AND reviewed_by IS NULL AND reviewed_at IS NULL AND approved_by IS NULL AND approved_at IS NULL
            AND evidence_reference='' AND evidence_sha256='' AND reason_code='' AND risk_tier='') OR
        (status='approved_pending_checker' AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL
            AND approved_by IS NULL AND approved_at IS NULL AND evidence_reference<>'' AND evidence_sha256<>''
            AND reason_code='document_verified' AND risk_tier IN ('low','medium','high')) OR
        (status='verified' AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL
            AND approved_by IS NOT NULL AND approved_at IS NOT NULL AND approved_by<>reviewed_by
            AND evidence_reference<>'' AND evidence_sha256<>'' AND reason_code='document_verified'
            AND risk_tier IN ('low','medium','high')) OR
        (status IN ('rejected','needs_update') AND reviewed_by IS NOT NULL AND reviewed_at IS NOT NULL
            AND approved_by IS NULL AND approved_at IS NULL AND reason_code<>''
            AND reason_code<>'document_verified')
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS wallet_kyc_one_pending_case_per_user_uidx
    ON wallet_kyc_cases(user_id)
    WHERE status IN ('submitted','approved_pending_checker');
CREATE UNIQUE INDEX IF NOT EXISTS wallet_kyc_active_document_fingerprint_uidx
    ON wallet_kyc_cases(document_fingerprint)
    WHERE status IN ('submitted','approved_pending_checker','verified');
CREATE INDEX IF NOT EXISTS wallet_kyc_case_queue_idx
    ON wallet_kyc_cases(status,submitted_at,id);
CREATE INDEX IF NOT EXISTS wallet_kyc_user_history_idx
    ON wallet_kyc_cases(user_id,created_at DESC,id DESC);

CREATE TABLE IF NOT EXISTS wallet_kyc_reviews (
    id BIGSERIAL PRIMARY KEY,
    case_id TEXT NOT NULL REFERENCES wallet_kyc_cases(id) ON DELETE RESTRICT,
    actor_user_id TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE RESTRICT,
    action TEXT NOT NULL CHECK (action IN ('submitted','proposed_verification','rejected','needs_update','checker_approved')),
    reason_code TEXT NOT NULL DEFAULT '',
    evidence_reference TEXT NOT NULL DEFAULT '',
    evidence_sha256 TEXT NOT NULL DEFAULT '',
    risk_tier TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS wallet_kyc_reviews_case_time_idx
    ON wallet_kyc_reviews(case_id,created_at,id);

CREATE OR REPLACE FUNCTION protect_wallet_kyc_case()
RETURNS trigger AS $$
DECLARE
    applicant_role TEXT;
    applicant_status TEXT;
    applicant_phone_verified_at TIMESTAMPTZ;
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'KYC cases cannot be deleted';
    END IF;
    IF TG_OP='INSERT' THEN
        IF NEW.status <> 'submitted' OR NEW.reviewed_by IS NOT NULL OR NEW.approved_by IS NOT NULL THEN
            RAISE EXCEPTION 'KYC cases must begin in submitted state';
        END IF;
        SELECT role,status,phone_verified_at INTO applicant_role,applicant_status,applicant_phone_verified_at
        FROM wallet_users WHERE id=NEW.user_id FOR KEY SHARE;
        IF applicant_role NOT IN ('customer','merchant') OR applicant_status <> 'active' OR applicant_phone_verified_at IS NULL THEN
            RAISE EXCEPTION 'KYC submission requires an active phone-verified customer or merchant';
        END IF;
        RETURN NEW;
    END IF;

    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.user_id IS DISTINCT FROM OLD.user_id
       OR NEW.document_type IS DISTINCT FROM OLD.document_type
       OR NEW.issuing_country IS DISTINCT FROM OLD.issuing_country
       OR NEW.document_expiry_date IS DISTINCT FROM OLD.document_expiry_date
       OR NEW.document_last4 IS DISTINCT FROM OLD.document_last4
       OR NEW.document_fingerprint IS DISTINCT FROM OLD.document_fingerprint
       OR NEW.profile_ciphertext IS DISTINCT FROM OLD.profile_ciphertext
       OR NEW.profile_key_version IS DISTINCT FROM OLD.profile_key_version
       OR NEW.consent_version IS DISTINCT FROM OLD.consent_version
       OR NEW.consented_at IS DISTINCT FROM OLD.consented_at
       OR NEW.submitted_at IS DISTINCT FROM OLD.submitted_at
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'KYC applicant data is immutable after submission';
    END IF;

    IF OLD.status='submitted' AND NEW.status IN ('approved_pending_checker','rejected','needs_update')
       AND NEW.reviewed_by IS NOT NULL AND NEW.reviewed_at IS NOT NULL
       AND NEW.approved_by IS NULL AND NEW.approved_at IS NULL THEN
        IF NEW.status='approved_pending_checker'
           AND (NEW.evidence_reference='' OR NEW.evidence_sha256='' OR NEW.reason_code<>'document_verified'
                OR NEW.risk_tier NOT IN ('low','medium','high')) THEN
            RAISE EXCEPTION 'KYC verification proposal requires evidence, reason, and risk tier';
        END IF;
        IF NEW.status IN ('rejected','needs_update') AND NEW.reason_code IN ('','document_verified') THEN
            RAISE EXCEPTION 'KYC rejection or update request requires a reason code';
        END IF;
        RETURN NEW;
    END IF;

    IF OLD.status='approved_pending_checker' AND NEW.status='verified'
       AND NEW.reviewed_by IS NOT DISTINCT FROM OLD.reviewed_by
       AND NEW.reviewed_at IS NOT DISTINCT FROM OLD.reviewed_at
       AND NEW.evidence_reference IS NOT DISTINCT FROM OLD.evidence_reference
       AND NEW.evidence_sha256 IS NOT DISTINCT FROM OLD.evidence_sha256
       AND NEW.reason_code IS NOT DISTINCT FROM OLD.reason_code
       AND NEW.risk_tier IS NOT DISTINCT FROM OLD.risk_tier
       AND NEW.approved_by IS NOT NULL AND NEW.approved_by<>OLD.reviewed_by
       AND NEW.approved_at IS NOT NULL THEN
        RETURN NEW;
    END IF;

    RAISE EXCEPTION 'invalid KYC case state transition';
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS wallet_kyc_case_guard_trigger ON wallet_kyc_cases;
CREATE TRIGGER wallet_kyc_case_guard_trigger
    BEFORE INSERT OR UPDATE OR DELETE ON wallet_kyc_cases
    FOR EACH ROW EXECUTE FUNCTION protect_wallet_kyc_case();

CREATE OR REPLACE FUNCTION protect_wallet_kyc_review()
RETURNS trigger AS $$
BEGIN
    RAISE EXCEPTION 'KYC review history is immutable';
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS wallet_kyc_review_immutable_trigger ON wallet_kyc_reviews;
CREATE TRIGGER wallet_kyc_review_immutable_trigger
    BEFORE UPDATE OR DELETE ON wallet_kyc_reviews
    FOR EACH ROW EXECUTE FUNCTION protect_wallet_kyc_review();

CREATE OR REPLACE FUNCTION audit_wallet_kyc_case_change()
RETURNS trigger AS $$
DECLARE
    event_actor TEXT;
    event_action TEXT;
BEGIN
    IF TG_OP='INSERT' THEN
        event_actor := NEW.user_id;
        event_action := 'submitted';
    ELSE
        CASE NEW.status
            WHEN 'approved_pending_checker' THEN
                event_actor := NEW.reviewed_by;
                event_action := 'proposed_verification';
            WHEN 'rejected' THEN
                event_actor := NEW.reviewed_by;
                event_action := 'rejected';
            WHEN 'needs_update' THEN
                event_actor := NEW.reviewed_by;
                event_action := 'needs_update';
            WHEN 'verified' THEN
                event_actor := NEW.approved_by;
                event_action := 'checker_approved';
            ELSE
                RAISE EXCEPTION 'unsupported KYC audit transition';
        END CASE;
    END IF;

    INSERT INTO wallet_kyc_reviews(case_id,actor_user_id,action,reason_code,evidence_reference,evidence_sha256,risk_tier)
    VALUES(NEW.id,event_actor,event_action,NEW.reason_code,NEW.evidence_reference,NEW.evidence_sha256,NEW.risk_tier);
    INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,details)
    VALUES(event_actor,'kyc.case.'||event_action,'kyc_case',NEW.id,
        jsonb_build_object('status',NEW.status,'reason_code',NEW.reason_code,'risk_tier',NEW.risk_tier));
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS wallet_kyc_case_audit_trigger ON wallet_kyc_cases;
CREATE TRIGGER wallet_kyc_case_audit_trigger
    AFTER INSERT OR UPDATE OF status ON wallet_kyc_cases
    FOR EACH ROW EXECUTE FUNCTION audit_wallet_kyc_case_change();

INSERT INTO wallet_permissions(permission_key,resource,action,description) VALUES
    ('admin.kyc.read','kyc','read','View identity verification cases'),
    ('admin.kyc.review','kyc','review','Review submitted identity evidence'),
    ('admin.kyc.approve','kyc','approve','Independently approve proposed identity verification')
ON CONFLICT(permission_key) DO UPDATE
SET resource=EXCLUDED.resource,action=EXCLUDED.action,description=EXCLUDED.description;

INSERT INTO wallet_role_permissions(role_key,permission_key)
SELECT 'admin',permission_key FROM wallet_permissions
WHERE permission_key IN ('admin.kyc.read','admin.kyc.review','admin.kyc.approve')
ON CONFLICT(role_key,permission_key) DO NOTHING;
