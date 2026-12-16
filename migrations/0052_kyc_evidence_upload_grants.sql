-- Upload-only credentials for applicants who have no wallet session yet.
-- The raw token is returned once by the application; only its SHA-256 hash is stored.
CREATE TABLE IF NOT EXISTS wallet_kyc_evidence_upload_grants (
    id TEXT PRIMARY KEY CHECK (id ~ '^kyc-upload-grant-[0-9a-f]{32}$'),
    token_hash CHAR(64) NOT NULL UNIQUE CHECK (token_hash ~ '^[0-9a-f]{64}$'),
    case_id TEXT NOT NULL REFERENCES wallet_kyc_cases(id) ON DELETE RESTRICT,
    user_id TEXT NOT NULL REFERENCES wallet_users(id) ON DELETE RESTRICT,
    max_uploads SMALLINT NOT NULL DEFAULT 4 CHECK (max_uploads BETWEEN 1 AND 4),
    uploads_created SMALLINT NOT NULL DEFAULT 0 CHECK (uploads_created BETWEEN 0 AND max_uploads),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    CHECK (expires_at > created_at),
    CHECK (revoked_at IS NULL OR revoked_at >= created_at)
);

CREATE INDEX IF NOT EXISTS wallet_kyc_evidence_upload_grants_case_idx
    ON wallet_kyc_evidence_upload_grants(case_id, created_at DESC);

CREATE INDEX IF NOT EXISTS wallet_kyc_evidence_upload_grants_expiry_idx
    ON wallet_kyc_evidence_upload_grants(expires_at)
    WHERE revoked_at IS NULL;

-- A grant is bound permanently to one submitted case and one applicant.
-- It cannot be extended, repointed, or have its upload budget enlarged.
CREATE OR REPLACE FUNCTION protect_wallet_kyc_evidence_upload_grant()
RETURNS trigger AS $$
BEGIN
    IF TG_OP='DELETE' THEN
        RAISE EXCEPTION 'KYC evidence upload grants cannot be deleted directly';
    END IF;
    IF TG_OP='INSERT' THEN
        IF NEW.uploads_created<>0 OR NEW.revoked_at IS NOT NULL THEN
            RAISE EXCEPTION 'KYC evidence upload grant must begin unused and active';
        END IF;
        IF NOT EXISTS (
            SELECT 1 FROM wallet_kyc_cases c
            WHERE c.id=NEW.case_id AND c.user_id=NEW.user_id AND c.status='submitted'
        ) THEN
            RAISE EXCEPTION 'KYC evidence upload grant must bind to an applicants submitted case';
        END IF;
        RETURN NEW;
    END IF;

    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.token_hash IS DISTINCT FROM OLD.token_hash
       OR NEW.case_id IS DISTINCT FROM OLD.case_id
       OR NEW.user_id IS DISTINCT FROM OLD.user_id
       OR NEW.max_uploads IS DISTINCT FROM OLD.max_uploads
       OR NEW.created_at IS DISTINCT FROM OLD.created_at
       OR NEW.expires_at IS DISTINCT FROM OLD.expires_at THEN
        RAISE EXCEPTION 'KYC evidence upload grant identity and limits are immutable';
    END IF;
    IF NEW.uploads_created < OLD.uploads_created
       OR NEW.uploads_created > OLD.uploads_created + 1
       OR (NEW.revoked_at IS NOT NULL AND OLD.revoked_at IS NOT NULL) THEN
        RAISE EXCEPTION 'invalid KYC evidence upload grant mutation';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS wallet_kyc_evidence_upload_grant_guard_trigger ON wallet_kyc_evidence_upload_grants;
CREATE TRIGGER wallet_kyc_evidence_upload_grant_guard_trigger
    BEFORE INSERT OR UPDATE OR DELETE ON wallet_kyc_evidence_upload_grants
    FOR EACH ROW EXECUTE FUNCTION protect_wallet_kyc_evidence_upload_grant();

CREATE OR REPLACE FUNCTION audit_wallet_kyc_evidence_upload_grant_change()
RETURNS trigger AS $$
BEGIN
    INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,details)
    VALUES(NEW.user_id,'kyc.evidence.upload_grant.'||
        CASE WHEN TG_OP='INSERT' THEN 'issued'
             WHEN NEW.revoked_at IS NOT NULL AND OLD.revoked_at IS NULL THEN 'revoked'
             ELSE 'used' END,
        'kyc_evidence_upload_grant',NEW.id,
        jsonb_build_object('case_id',NEW.case_id,'uploads_created',NEW.uploads_created,
                           'max_uploads',NEW.max_uploads,'expires_at',NEW.expires_at));
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS wallet_kyc_evidence_upload_grant_audit_trigger ON wallet_kyc_evidence_upload_grants;
CREATE TRIGGER wallet_kyc_evidence_upload_grant_audit_trigger
    AFTER INSERT OR UPDATE ON wallet_kyc_evidence_upload_grants
    FOR EACH ROW EXECUTE FUNCTION audit_wallet_kyc_evidence_upload_grant_change();
