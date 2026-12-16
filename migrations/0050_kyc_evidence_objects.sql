-- Durable upload intents and verified KYC evidence metadata.
-- Object bytes remain exclusively in the private S3-compatible bucket.
CREATE TABLE IF NOT EXISTS wallet_kyc_evidence (
    id TEXT PRIMARY KEY CHECK (id ~ '^vault-[0-9a-f]{32}$'),
    case_id TEXT NOT NULL REFERENCES wallet_kyc_cases(id) ON DELETE RESTRICT,
    user_id TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE RESTRICT,
    object_key TEXT NOT NULL UNIQUE CHECK (object_key ~ '^kyc-evidence/[0-9a-f]{64}$'),
    expected_content_type TEXT NOT NULL CHECK (expected_content_type IN ('image/jpeg','image/png','image/webp','application/pdf')),
    expected_size BIGINT NOT NULL CHECK (expected_size BETWEEN 1 AND 10485760),
    expected_sha256 CHAR(64) NOT NULL CHECK (expected_sha256 ~ '^[0-9a-f]{64}$'),
    actual_content_type TEXT NOT NULL DEFAULT '',
    actual_size BIGINT,
    actual_sha256 CHAR(64) NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'upload_pending'
        CHECK (status IN ('upload_pending','uploaded','scanning','available','rejected','expired')),
    scanner_name TEXT NOT NULL DEFAULT '',
    scanner_version TEXT NOT NULL DEFAULT '',
    scanner_verdict TEXT NOT NULL DEFAULT '',
    scanner_completed_at TIMESTAMPTZ,
    uploaded_at TIMESTAMPTZ,
    available_at TIMESTAMPTZ,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (actual_content_type = '' OR actual_content_type IN ('image/jpeg','image/png','image/webp','application/pdf')),
    CHECK (actual_size IS NULL OR actual_size BETWEEN 1 AND 10485760),
    CHECK (actual_sha256 = '' OR actual_sha256 ~ '^[0-9a-f]{64}$'),
    CHECK (
        (status='upload_pending' AND uploaded_at IS NULL AND available_at IS NULL AND scanner_verdict='') OR
        (status='uploaded' AND uploaded_at IS NOT NULL AND available_at IS NULL AND scanner_verdict='') OR
        (status='scanning' AND uploaded_at IS NOT NULL AND available_at IS NULL AND scanner_verdict='') OR
        (status='available' AND uploaded_at IS NOT NULL AND available_at IS NOT NULL
            AND actual_content_type<>'' AND actual_size IS NOT NULL AND actual_sha256<>''
            AND scanner_name<>'' AND scanner_version<>'' AND scanner_verdict='clean' AND scanner_completed_at IS NOT NULL) OR
        (status='rejected' AND available_at IS NULL AND scanner_verdict IN ('infected','unsupported','integrity_mismatch','scan_error')) OR
        (status='expired' AND available_at IS NULL)
    )
);
CREATE INDEX IF NOT EXISTS wallet_kyc_evidence_case_idx
    ON wallet_kyc_evidence(case_id,created_at,id);
CREATE INDEX IF NOT EXISTS wallet_kyc_evidence_expiry_idx
    ON wallet_kyc_evidence(status,expires_at)
    WHERE status IN ('upload_pending','uploaded','scanning');

CREATE OR REPLACE FUNCTION protect_wallet_kyc_evidence()
RETURNS trigger AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'KYC evidence metadata cannot be deleted directly';
    END IF;
    IF TG_OP='INSERT' THEN
        IF NEW.status<>'upload_pending' OR NEW.uploaded_at IS NOT NULL OR NEW.available_at IS NOT NULL THEN
            RAISE EXCEPTION 'KYC evidence must begin in upload_pending state';
        END IF;
        IF NOT EXISTS (
            SELECT 1 FROM wallet_kyc_cases c
            WHERE c.id=NEW.case_id AND c.user_id=NEW.user_id AND c.status='submitted'
        ) THEN
            RAISE EXCEPTION 'KYC evidence must belong to an applicant submitted case';
        END IF;
        RETURN NEW;
    END IF;

    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.case_id IS DISTINCT FROM OLD.case_id
       OR NEW.user_id IS DISTINCT FROM OLD.user_id
       OR NEW.object_key IS DISTINCT FROM OLD.object_key
       OR NEW.expected_content_type IS DISTINCT FROM OLD.expected_content_type
       OR NEW.expected_size IS DISTINCT FROM OLD.expected_size
       OR NEW.expected_sha256 IS DISTINCT FROM OLD.expected_sha256
       OR NEW.expires_at IS DISTINCT FROM OLD.expires_at
       OR NEW.created_at IS DISTINCT FROM OLD.created_at THEN
        RAISE EXCEPTION 'KYC evidence upload intent is immutable';
    END IF;

    IF OLD.status='upload_pending' AND NEW.status IN ('uploaded','rejected','expired')
       AND NEW.uploaded_at IS NOT NULL AND NEW.available_at IS NULL THEN
        RETURN NEW;
    END IF;
    IF OLD.status='uploaded' AND NEW.status IN ('scanning','rejected','expired')
       AND NEW.available_at IS NULL THEN
        RETURN NEW;
    END IF;
    IF OLD.status='scanning' AND NEW.status='available' AND NEW.available_at IS NOT NULL THEN
        RETURN NEW;
    END IF;
    IF OLD.status='scanning' AND NEW.status='rejected' AND NEW.available_at IS NULL THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'invalid KYC evidence state transition';
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS wallet_kyc_evidence_guard_trigger ON wallet_kyc_evidence;
CREATE TRIGGER wallet_kyc_evidence_guard_trigger
    BEFORE INSERT OR UPDATE OR DELETE ON wallet_kyc_evidence
    FOR EACH ROW EXECUTE FUNCTION protect_wallet_kyc_evidence();

CREATE OR REPLACE FUNCTION audit_wallet_kyc_evidence_change()
RETURNS trigger AS $$
DECLARE
    actor TEXT;
BEGIN
    actor := NEW.user_id;
    INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,details)
    VALUES(actor,'kyc.evidence.'||NEW.status,'kyc_evidence',NEW.id,
        jsonb_build_object('case_id',NEW.case_id,'status',NEW.status,'content_type',NEW.actual_content_type,'size',NEW.actual_size));
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS wallet_kyc_evidence_audit_trigger ON wallet_kyc_evidence;
CREATE TRIGGER wallet_kyc_evidence_audit_trigger
    AFTER INSERT OR UPDATE ON wallet_kyc_evidence
    FOR EACH ROW EXECUTE FUNCTION audit_wallet_kyc_evidence_change();
