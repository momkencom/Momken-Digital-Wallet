-- Permit a pending customer to submit their first KYC case only inside
-- the transaction that locks and consumes its matching onboarding continuation.
CREATE OR REPLACE FUNCTION protect_wallet_kyc_case()
RETURNS trigger AS $$
DECLARE
    applicant_role TEXT;
    applicant_status TEXT;
    applicant_phone_verified_at TIMESTAMPTZ;
    continuation_id TEXT;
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
        continuation_id := NULLIF(current_setting('momken.onboarding_continuation_id', true), '');
        IF applicant_role NOT IN ('customer','merchant') OR applicant_phone_verified_at IS NULL THEN
            RAISE EXCEPTION 'KYC submission requires a phone-verified customer or merchant';
        END IF;
        IF applicant_status <> 'active' AND NOT (
            applicant_status='pending_verification'
            AND applicant_role='customer'
            AND continuation_id IS NOT NULL
            AND EXISTS (
                SELECT 1 FROM wallet_onboarding_continuations c
                WHERE c.id=continuation_id
                  AND c.user_id=NEW.user_id
                  AND c.phone_e164=(SELECT phone_e164 FROM wallet_users WHERE id=NEW.user_id)
                  AND c.consumed_at IS NULL
                  AND c.revoked_at IS NULL
                  AND c.expires_at>now()
            )
        ) THEN
            RAISE EXCEPTION 'KYC submission requires an active account or valid onboarding continuation';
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
