# ADR 0002: Independent S3-compatible KYC evidence storage

- Status: Accepted
- Date: 2026-12-16
- Scope: KYC evidence for the Momken Digital Wallet

## Decision

Store identity-document evidence in a dedicated private S3-compatible object store, independent from the wallet PostgreSQL database and independent from Momken Cloud Files.

The wallet owns the evidence lifecycle and authorization. The object store owns encrypted object bytes. PostgreSQL stores only opaque object identifiers, upload state, declared and verified content metadata, SHA-256 checksum, case/user association, timestamps, and audit state.

## Upload and review flow

1. An eligible applicant submits the KYC case using the existing authenticated or restricted onboarding flow.
2. The wallet API authorizes evidence upload for that case and issues a short-lived presigned PUT URL for one opaque, server-generated object key.
3. The client uploads directly to the private bucket. The URL is single-object, short-lived, content-type/length/checksum constrained where supported, and cannot list or read bucket contents.
4. The client calls the completion endpoint. The API performs an authenticated object HEAD, verifies object size, media type, checksum, and metadata against the upload intent, and only then marks the evidence available.
5. KYC review requires at least one available evidence object. The API—not the client—supplies the canonical opaque evidence reference and verified SHA-256 to the review transition.
6. A reviewer with the KYC evidence permission receives a short-lived presigned GET URL only after authorization. No public object URLs are stored or returned.

## Security invariants

- Bucket access is private; public ACLs and public website hosting are disabled.
- Object keys are random and contain no phone number, user ID, document number, or other PII.
- The client never chooses an object key, bucket, endpoint, or storage path.
- Upload intents are bound to one KYC case, one applicant, one expected object size, one allowed media type, and one SHA-256 digest.
- Completion is idempotent. Repeated completion must resolve to the same object and checksum; mismatches fail closed.
- Presigned URLs are short-lived and scoped to one object and one HTTP method.
- Server-side encryption is required. SSE-S3 is the minimum; SSE-KMS is preferred where the provider supports it and a managed key is configured.
- The API never logs presigned URLs, authorization headers, document bytes, raw document numbers, or storage credentials.
- Reviewer download is permission-gated and audited. Applicant access is limited to their own case.
- Malware/content inspection is required before an object becomes reviewable. Until an inspector is configured and returns a clean result, the object remains quarantined and KYC review cannot use it.
- Retention, legal hold, deletion, backup, residency, and key-rotation policies must be configured for the selected provider before production use.

## Consistency and failure handling

Object storage and PostgreSQL do not share a transaction. The durable upload intent is created first. An upload that succeeds but whose completion request is lost remains an unverified object and can be reconciled or expired. A failed object upload never becomes reviewable. Completion uses HEAD and checksum verification rather than trusting a client callback. Cleanup is a separate idempotent process and must not delete an object referenced by a submitted, verified, or legally held case.

No automatic retry may create a second object for the same intent. An unknown PUT outcome is resolved by HEAD on the same generated key.

## Configuration

The API requires explicit S3 endpoint, region, bucket, access key, secret key, and a presign TTL. Path-style addressing is configurable for MinIO and compatible providers. Production startup must fail closed if evidence upload is enabled without the complete configuration or if the private-bucket/security prerequisites are not confirmed operationally. Secrets are injected through the deployment secret manager and are never committed.

## Consequences

- The KYC applicant experience includes secure document upload.
- The wallet remains provider-neutral through an internal evidence storage interface.
- The provider can be changed without changing KYC domain logic.
- The project must operate a private object store, malware inspection, retention, backup, and reconciliation.
- This decision does not assert regulatory compliance or select a legal data-residency basis.
