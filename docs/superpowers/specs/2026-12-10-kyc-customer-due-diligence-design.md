# KYC and customer due-diligence design

## Intent

Add a controlled identity-verification case workflow for customer account holders and merchant applicants. The immediate objective is an auditable manual-review process, not a claim of regulatory compliance or automated identity proofing.

## Scope

- An authenticated, phone-verified customer or merchant submits an individual identity case.
- The application stores legal name and date of birth encrypted with an application-managed AES-256-GCM key.
- Government document numbers are never stored in plaintext. The service normalizes the submitted number, stores only its final four characters and a keyed HMAC fingerprint, and rejects duplicate active/verified fingerprints.
- The applicant does not upload document bytes to the wallet API. An authorized reviewer attaches a non-URL reference and SHA-256 digest for evidence held in an independently approved private evidence vault.
- An administrator proposes verification, rejection, or a request for updated evidence. Verification remains pending until a different administrator approves it.
- Every submission, review, and checker decision is append-only and audited.
- New merchant applications cannot be approved until the account holder has a verified, unexpired individual KYC case.
- Existing merchant accounts are not bulk-blocked or reclassified.
- Customer transfers, purchases, and refunds are not automatically blocked by KYC status in this phase; applicable jurisdictional and product policy must be approved separately.

## Non-goals

- No automated face match, liveness, OCR, sanctions/PEP screening, AML risk scoring, or external identity-provider integration.
- No identity document or biometric upload, storage, or public URL serving.
- No legal interpretation of Yemen or other jurisdiction-specific KYC requirements.
- No customer transaction freeze, existing-account migration, or production migration execution.

## Data and security

- KYC_DATA_ENCRYPTION_KEY and KYC_IDENTITY_HMAC_SECRET are separate secrets, each at least 32 characters. KYC submission is unavailable unless both are configured.
- Encrypted profile payloads use AES-256-GCM with case/user-bound additional authenticated data and key version 1.
- Document fingerprints use HMAC-SHA-256 over issuing country, document type, and normalized document number. Raw numbers are discarded after request processing.
- Evidence references are opaque vault object identifiers, not URLs. A reviewer attests that the referenced object and digest were checked out of band.
- API responses never return document fingerprints or raw document numbers. User status responses expose only a masked document identifier.
- KYC case details are available only to users who own the case or administrators with the specific KYC read permission.
- Verification requires two distinct administrators: reviewer and checker.
- Audit and review records are immutable. No document bytes, biometric data, or full identity numbers enter application logs or fixtures.

## Lifecycle

submitted -> approved_pending_checker -> verified

submitted -> rejected

submitted -> needs_update

A new case may be submitted after rejection or needs_update. One pending case per user is permitted. Verified document fingerprints remain reserved against duplicate use.

## Approaches considered

1. Manual-review first with encrypted profile and external evidence reference (selected). Fits the existing Go/PostgreSQL/RBAC stack, avoids storing document images, and can operate without claiming an unverified provider result. It requires an independently approved evidence vault and trained reviewers.
2. Immediate third-party eKYC integration. Deferred because no provider, contract, data-residency terms, or jurisdictional assurance requirements have been selected.
3. Store raw documents in the wallet database. Rejected because it expands the sensitive-data and retention blast radius and there is no approved evidence-storage lifecycle.

## Acceptance criteria

- Invalid, expired, or unconsented submissions are rejected.
- A raw document number is never persisted; same normalized identity produces the same HMAC fingerprint.
- Duplicate active/verified document fingerprints and duplicate pending cases are rejected transactionally.
- Legal name and date of birth are encrypted and authenticated; wrong keys or modified ciphertext fail closed.
- Verification cannot be proposed without an evidence reference, valid SHA-256 digest, controlled reason code, and risk tier.
- The same administrator cannot both review and approve a verification.
- Review and audit records cannot be updated or deleted.
- New merchant activation is blocked without a verified, unexpired KYC case.
- Existing merchants and customer transaction behavior remain unchanged.
- No production provider, production migration, or account restriction is activated by this work.
