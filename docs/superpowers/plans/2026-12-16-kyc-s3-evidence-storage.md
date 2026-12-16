# KYC S3 Evidence Storage Implementation Plan

> Scope: implement the accepted ADR 0002 on `feat/universal-phone-otp-login`. No production configuration, migration execution, or deployment is included.

## Goal

Enable applicants to upload identity evidence to an independent private S3-compatible object store, and allow only authorized KYC reviewers to access verified, scanned evidence.

## Required invariants

- An upload intent is bound to one case, owner, expected size, allowed media type, and SHA-256.
- The server generates opaque object keys; client-supplied keys and URLs are rejected.
- A document is not reviewable until authenticated HEAD verification and malware inspection both succeed.
- Reviewer GET links are short-lived and issued only after the specific KYC evidence-read permission check.
- The DB is authoritative for evidence state. S3 object existence alone never grants access.
- S3 and PostgreSQL are not a distributed transaction: unknown PUT/complete outcomes are resolved against the same key and durable intent.
- No presigned URL, storage credential, document bytes, or raw identity number enters logs.

## Tasks

### 1. Storage adapter and configuration
- Add an internal provider-neutral interface for presign PUT, HEAD, presign GET, and delete.
- Implement S3-compatible storage using the official AWS SDK for Go v2.
- Support endpoint override, region, bucket, path-style addressing, upload/download URL TTLs, and optional KMS key ID.
- Validate configuration as an all-or-nothing group; never provide an implicit local filesystem fallback.
- Add adapter tests using a local S3-compatible test service or HTTP test double.

### 2. Evidence intent and persistence
- Add a new additive migration for upload intents/evidence objects, case/user foreign keys, allowed media types, bounded sizes, checksum shape, lifecycle states, and unique opaque object keys.
- Persist intent before returning a presigned URL.
- Add atomic completion transition and idempotent retry behavior.
- Do not place document bytes in PostgreSQL.

### 3. HTTP API and authorization
- Add applicant upload-intent and completion endpoints for authenticated and restricted onboarding users.
- Verify onboarding continuation ownership without exposing or consuming it a second time.
- Add reviewer evidence-download endpoint behind a dedicated RBAC permission.
- Return `Cache-Control: no-store`; never return raw object-store URLs except short-lived presigned URLs to the authorized caller.
- Add request body and upload size limits.

### 4. Integrity and malware inspection
- Verify object size, content type, checksum, and server metadata using authenticated HEAD.
- Add a malware scanner interface and a fail-closed implementation. Until a real scanner is configured, uploads remain quarantined and cannot be reviewed.
- Reject SVG, HTML, archives, executable formats, and unknown media types; allow only explicitly configured raster image/PDF types.
- Do not trust the file extension or client-provided MIME type as proof of content.

### 5. KYC review integration
- Remove reviewer-supplied arbitrary evidence references/checksums as the source of truth.
- Require an available, clean evidence row for verification.
- Copy the canonical object reference and verified checksum into immutable KYC review/audit history.
- Ensure evidence metadata cannot be changed after review/verification.

### 6. Tests and verification
- Unit tests: URL scope/TTL, key randomness, config validation, checksum mismatch, size/type mismatch, expired intent, duplicate completion, scanner rejection, unauthorized access, cross-user access, and no-store.
- PostgreSQL integration tests: ownership, unique keys, state transitions, review requiring clean evidence, concurrent completion, and cleanup constraints.
- Run `go test -race ./...`, `go vet ./...`, `go build ./...`, migration CI, and `git diff --check`.
- Test against a disposable S3-compatible service; do not use production buckets or real customer documents.

## Explicitly excluded

- No production bucket creation or modification.
- No production credentials or secrets.
- No production migration or deployment.
- No merge to main.
- No claim of production readiness until real provider, scanner, retention, backup, and staged end-to-end tests pass.
