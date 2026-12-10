# Merchant Settlement Batches Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add idempotent, dual-controlled merchant settlement batches from applied purchases and refunds without moving funds.

**Architecture:** A PostgreSQL-backed `internal/settlements` module calculates per-merchant/per-currency payable batches and stores immutable source items. Admin-only HTTP handlers create, inspect, approve, and cancel drafts; approval never initiates a payout.

**Tech Stack:** Go, PostgreSQL/pgx, existing auth and wallet permission patterns, OpenAPI YAML, isolated-schema integration tests.

**Spec:** `docs/superpowers/specs/2026-12-10-merchant-settlement-batches-design.md`

## Global Constraints

- Work on `main` only; no force push.
- No Docker in development.
- Use exact integer minor units and PostgreSQL `NUMERIC(78,0)`; never float money.
- No Blnk calls, production migrations, deployments, restarts, or real payouts.
- Preserve all `.momken-backups` and existing database dump files.
- API does not run migrations automatically; require migration 0038 at startup.

## Review Focus

- Same source row selected by concurrent batch requests — assert only one active allocation.
- Same idempotency key with changed merchant/currency/cutoff — assert conflict.
- Refunds greater than purchases — assert no batch is created and sources remain eligible.
- Currency precision changes across source rows — assert fail-closed behavior.
- Maker attempts self-approval or cancels an approved batch — assert denial and unchanged audit/state.

---

### Task 1: Settlement schema and migration

**Files:**
- Create: `migrations/0038_merchant_settlement_batches.sql`
- Test: `internal/settlements/postgres_integration_test.go`

**Interfaces:**
- Tables: `wallet_merchant_settlement_batches`, `wallet_merchant_settlement_items`.
- Permission keys: `admin.merchant_settlements.read`, `admin.merchant_settlements.manage`, `admin.merchant_settlements.approve`.

- [ ] Write migration integration tests for immutable totals/items, active source allocation uniqueness, and draft-only release.
- [ ] Run the focused migration test and verify it fails before migration exists.
- [ ] Add additive tables, constraints, partial unique index, triggers, and admin permission grants.
- [ ] Run isolated PostgreSQL migration test twice to verify idempotence.

### Task 2: Settlement domain and repository

**Files:**
- Create: `internal/settlements/model.go`
- Create: `internal/settlements/postgres.go`
- Create: `internal/settlements/postgres_integration_test.go`

**Interfaces:**
- `CreateBatch(ctx context.Context, request CreateRequest) (Batch, bool, error)`
- `GetBatch(ctx context.Context, id string) (Batch, []Item, error)`
- `ListBatches(ctx context.Context, filter ListFilter) ([]Batch, error)`
- `ApproveBatch(ctx context.Context, id, checkerID string) (Batch, error)`
- `CancelBatch(ctx context.Context, id, actorID string) (Batch, error)`

- [ ] Test exact purchase/refund net totals, fee audit totals, cutoff filtering, and precision mismatch.
- [ ] Test idempotent replay/conflict and concurrent allocation serialization.
- [ ] Implement transaction-scoped merchant/currency advisory lock and row locks.
- [ ] Implement atomic batch+item insertion, checker approval, draft cancellation, and audit records.

### Task 3: Settlement service and API

**Files:**
- Create: `internal/settlements/service.go`
- Create: `internal/settlements/http.go`
- Create: `internal/settlements/service_test.go`
- Create: `internal/settlements/http_test.go`
- Modify: `cmd/api/main.go`

**Interfaces:**
- Admin endpoints: `GET/POST /v1/admin/merchant-settlements`, `GET /v1/admin/merchant-settlements/{id}`, `POST /{id}/approve`, `POST /{id}/cancel`.
- Permissions: read/manage/approve as specified in the design.

- [ ] Test authentication, role/permission enforcement, strict JSON parsing, idempotency header, cutoff validation, and no payout side effect.
- [ ] Implement service validation and HTTP status mapping.
- [ ] Wire admin routes and startup schema guard for migration 0038.

### Task 4: Contract and operational documentation

**Files:**
- Modify: `internal/platform/apidocs/openapi.yaml`
- Modify: `docs/operations/development.md`
- Modify: `docs/operations/production-readiness.md`
- Modify: `docs/architecture/client-api.md`

- [ ] Document batch totals, statuses, approval separation, and the explicit no-payout boundary.
- [ ] Require migrations through 0038 before API startup.
- [ ] Verify OpenAPI parsing tests.

### Task 5: Verification and delivery

- [ ] Run `MOMKEN_TEST_DATABASE_URL=... go test ./... -count=1`.
- [ ] Run race tests for settlements, purchases, transfers, and reconciliation.
- [ ] Run `go vet ./...`, `go build ./cmd/api`, and `git diff --check`.
- [ ] Commit and push `main`; verify local and remote SHAs match.
- [ ] Do not apply migration 0038 to dev/prod or deploy without separate explicit authorization.
