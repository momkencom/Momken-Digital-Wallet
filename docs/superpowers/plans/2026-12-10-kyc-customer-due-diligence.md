# KYC and Customer Due-Diligence Implementation Plan

> For agentic workers: REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox syntax for tracking.

**Goal:** Add a privacy-minimized, encrypted, maker-checker KYC workflow and require verified identity before new merchant activation.

**Architecture:** A dedicated internal/kyc package owns validation, HMAC fingerprinting, AES-GCM profile protection, PostgreSQL persistence, and customer/admin APIs. Migration 0040 adds immutable KYC cases/reviews and permissions; the existing merchant approval transaction checks verified KYC before role promotion.

**Tech Stack:** Go, PostgreSQL, pgx, AES-256-GCM, HMAC-SHA-256, net/http, existing auth/RBAC.

**Spec:** docs/superpowers/specs/2026-12-10-kyc-customer-due-diligence-design.md

## Global Constraints

- Work on main only, as explicitly required by the project owner.
- Do not use Docker in development.
- Do not execute production migrations, send documents to third parties, or change existing account statuses.
- Never store raw document numbers or document bytes.
- Require both KYC secrets (minimum 32 characters) before accepting submissions.
- Keep merchant verification maker-checker and audit trails immutable.
- Do not gate customer money movement on KYC in this phase.

## Review Focus

- Duplicate document numbers submitted concurrently by different users must not both become active.
- Same document number with different case/spacing must produce the same fingerprint.
- AES-GCM ciphertext must not decrypt with a wrong key or altered AAD.
- A reviewer must not approve their own verification.
- A merchant approval racing with KYC rejection/expiry must fail closed.
- Missing KYC secrets or migration 0040 must not silently enable submissions or merchant activation.

---

### Task 1: KYC schema and migration

**Files:**
- Create: migrations/0040_kyc_customer_due_diligence.sql
- Create: internal/kyc/postgres_integration_test.go

**Interfaces:**
- Tables: wallet_kyc_cases, wallet_kyc_reviews.
- Permissions: admin.kyc.read, admin.kyc.review, admin.kyc.approve.
- Statuses: submitted, approved_pending_checker, verified, rejected, needs_update.

- [ ] Write migration tests for unique pending cases, unique active/verified document fingerprints, required evidence for proposed verification, two-person approval, and immutable reviews.
- [ ] Run focused tests and confirm they fail before migration.
- [ ] Add migration 0040 with constraints, indexes, immutable triggers, audit permissions, and no backfill.
- [ ] Run migration integration tests.

### Task 2: KYC cryptography and domain service

**Files:**
- Create: internal/kyc/model.go
- Create: internal/kyc/crypto.go
- Create: internal/kyc/service.go
- Create: internal/kyc/service_test.go
- Modify: internal/platform/config/config.go
- Modify: internal/platform/config/config_test.go

**Interfaces:**
- NewService(store Store, encryptionSecret, fingerprintSecret string) *Service
- Submit(ctx, SubmitRequest) (Case, error)
- Review(ctx, id, reviewerID string, in ReviewRequest) (Case, error)
- Approve(ctx, id, checkerID string) (Case, error)
- AES-GCM profile AAD is caseID + NUL + userID.
- HMAC input is issuingCountry + NUL + documentType + NUL + normalizedDocumentNumber.

- [ ] Test normalization, deterministic HMAC, no plaintext document-number persistence, encryption round-trip, tamper detection, and decision validation.
- [ ] Run focused tests and observe RED.
- [ ] Implement the domain service and optional secret configuration.
- [ ] Run focused tests and observe GREEN.

### Task 3: PostgreSQL store and transactional lifecycle

**Files:**
- Create: internal/kyc/postgres.go
- Extend: internal/kyc/postgres_integration_test.go

**Interfaces:**
- SubmitCase(ctx, Case) (Case, error)
- OwnCase(ctx, userID string) (Case, error)
- ListCases(ctx, filter ListFilter) ([]Case, error)
- AdminCase(ctx, id string) (Case, error)
- ReviewCase(ctx, id, reviewerID string, in ReviewRequest) (Case, error)
- ApproveCase(ctx, id, checkerID string) (Case, error)

- [ ] Test transactional submission, duplicate fingerprints, pending-case uniqueness, maker-checker approval, immutable audit, and ownership scoping.
- [ ] Implement PostgreSQL transactions and map unique/foreign-key conflicts to domain errors.
- [ ] Run KYC integration tests.

### Task 4: Customer and admin APIs

**Files:**
- Create: internal/kyc/http.go
- Create: internal/kyc/http_test.go
- Modify: cmd/api/main.go
- Modify: internal/platform/apidocs/openapi.yaml

**Interfaces:**
- Customer: POST /v1/kyc/cases, GET /v1/kyc/cases/current.
- Admin: GET /v1/admin/kyc/cases, GET /v1/admin/kyc/cases/{id}, POST /{id}/review, POST /{id}/approve.
- Customer requests require authenticated, phone-verified customer/merchant accounts.
- Admin routes require the specific KYC RBAC permissions.
- All responses use Cache-Control: no-store.

- [ ] Test unauthenticated, unverified-phone, cross-user, non-admin, missing-evidence, self-approval, malformed JSON, and no-store behavior.
- [ ] Implement bounded handlers and register routes.
- [ ] Add OpenAPI paths and validate the YAML parser.

### Task 5: Merchant activation gate and operational docs

**Files:**
- Modify: internal/wallets/merchant_points.go
- Create: internal/wallets/merchant_kyc_integration_test.go
- Modify: cmd/api/main.go
- Modify: docs/operations/development.md
- Modify: docs/operations/production-readiness.md
- Create: docs/architecture/kyc-customer-due-diligence.md

- [ ] Test that new merchant approval fails without verified/unexpired KYC and succeeds with it.
- [ ] Add the KYC check inside the same merchant approval transaction.
- [ ] Make API startup fail closed if migration 0040 or required triggers are missing.
- [ ] Document secret setup, external evidence-vault requirements, retention/key-rotation caveats, and that customer money movement is not gated.
- [ ] Run go test ./..., focused go test -race, go vet ./..., go build ./cmd/api, git diff --check, and OpenAPI YAML parsing.
- [ ] Review the full diff, commit the phase, and verify local/remote main SHA after push.
