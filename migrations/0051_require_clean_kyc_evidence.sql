-- KYC reviewers cannot assert document evidence from client-supplied identifiers.
-- The canonical reference and digest are copied from a persisted, clean, available object.
CREATE OR REPLACE FUNCTION require_clean_kyc_evidence_for_verification()
RETURNS trigger AS $$
DECLARE
    evidence_id TEXT;
    evidence_digest CHAR(64);
BEGIN
    IF OLD.status='submitted' AND NEW.status='approved_pending_checker' THEN
        SELECT e.id,e.actual_sha256
          INTO evidence_id,evidence_digest
          FROM wallet_kyc_evidence e
         WHERE e.case_id=NEW.id
           AND e.user_id=NEW.user_id
           AND e.status='available'
           AND e.scanner_verdict='clean'
           AND e.scanner_completed_at IS NOT NULL
           AND e.actual_sha256 ~ '^[0-9a-f]{64}$'
         ORDER BY e.available_at DESC,e.id
         LIMIT 1;

        IF evidence_id IS NULL OR evidence_digest IS NULL THEN
            RAISE EXCEPTION USING
                ERRCODE='23514',
                CONSTRAINT='wallet_kyc_case_requires_clean_evidence',
                MESSAGE='KYC verification requires at least one available clean evidence object';
        END IF;

        NEW.evidence_reference := evidence_id;
        NEW.evidence_sha256 := evidence_digest;
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS wallet_kyc_case_evidence_requirement_trigger ON wallet_kyc_cases;
CREATE TRIGGER wallet_kyc_case_evidence_requirement_trigger
    BEFORE UPDATE OF status ON wallet_kyc_cases
    FOR EACH ROW EXECUTE FUNCTION require_clean_kyc_evidence_for_verification();
