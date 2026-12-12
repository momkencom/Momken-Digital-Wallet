# Microservices Migration Plan

## Objective

Move the existing Go modular monolith to independently deployable domain services without breaking public API contracts, losing workflow history, duplicating financial truth, or enabling real-money movement.

## Phase 0 — Architecture and safety baseline

- [x] Inventory current domain packages and deployment wiring.
- [x] Define target bounded contexts and ownership.
- [x] Preserve Blnk as the only ledger and balance authority.
- [x] Define strangler migration and financial guardrails.
- [ ] Approve service naming, repository strategy, runtime topology, and event broker.
- [ ] Add architecture decision and service ownership review to engineering workflow.

Exit criteria: approved service boundaries, explicit owners, API compatibility policy, and no unresolved cross-service table ownership.

## Phase 1 — Modular monolith hardening

- [ ] Add module dependency rules and architecture tests.
- [ ] Remove cross-module database access; each module exposes application ports.
- [ ] Define repository interfaces and transaction boundaries per bounded context.
- [x] Add the event envelope and transaction-scoped producer outbox append seam (initial demo-only Paylinks pilot; dispatcher/inbox remain open).
- [ ] Add correlation/causation IDs and OpenTelemetry propagation.
- [ ] Add contract tests for current public OpenAPI endpoints.
- [ ] Inventory every table, migration, trigger, foreign key, and SQL query by future owning context.
- [ ] Add baseline metrics for request latency, error rate, queue age, Blnk operation states, and reconciliation backlog.

Exit criteria: module boundaries are test-enforced, table ownership is complete, public contract snapshots pass.

## Phase 2 — Shared platform foundations

- [ ] Establish workload identity and service-to-service authorization.
- [ ] Select and deploy an event broker appropriate to measured throughput and operations capacity.
- [ ] Implement producer outbox and consumer inbox libraries with idempotency tests.
- [ ] Establish schema registry/versioning policy for events.
- [ ] Establish per-service database provisioning, migrations, backup, restore, and secret delivery.
- [ ] Establish service templates, health/readiness, graceful shutdown, telemetry, and release automation.
- [ ] Build gateway routing with legacy fallback and endpoint-level feature flags.

Exit criteria: a sample non-financial event can be published, consumed once logically, retried, replayed, traced, and recovered after broker/database interruption.

## Phase 3 — Extract low-risk services

Recommended order:
1. Notifications: extract provider delivery and delivery status; notification failure never reverses a business operation.
2. Compliance & Policy read APIs: extract versioned currency policies and read-only KYC/limit decisions before moving writes.
3. Identity & Access: extract only after token/session compatibility, MFA, phone verification, and gateway trust boundaries are contract-tested.
4. Customer & Wallet queries: move profile and recipient read models before wallet provisioning writes.

Exit criteria: traffic parity, auth/security tests, PII controls, operational dashboards, and rollback tested.

## Phase 4 — Extract financial workflow services

1. Payment Orchestration: move transfer and purchase workflow state, idempotency, and Blnk adapter behind a dedicated service API.
2. Merchant: extract merchant/partner ownership, paylinks, purchase acceptance, and fee-policy management.
3. Settlement & Payout: extract maker-checker workflows, beneficiaries, payout events, immutable reconciliation evidence, and settlement batches.
4. Statements & Reporting: move read projections only after source completeness and Blnk snapshot semantics are verified.

Financial cutover gates:
- No dual writes.
- Same idempotency key/reference semantics before and after cutover.
- Blnk transaction-state parity for APPLIED, REJECTED/VOID, INFLIGHT, QUEUED, and unknown cases.
- Reconciliation can detect missing, duplicated, delayed, and mismatched workflow records.
- Ledger-side and application-side audit evidence is retained.
- Failure injection proves no false success and no duplicate posting.
- Rollback cannot replay a completed financial command under a new reference.

Exit criteria: independently deployed service passes contract, integration, reconciliation, security, load, and rollback tests in synthetic-money environments.

## Phase 5 — Data ownership and legacy retirement

- [ ] Create per-service schema/database roles and isolated migrations.
- [ ] Backfill with checksums and deterministic reconciliation.
- [ ] Route reads to the new owner and compare results.
- [ ] Route writes only after outbox/cutover controls are proven.
- [ ] Observe for an agreed stability window.
- [ ] Remove old code paths and tables only after explicit approval and verified backups.

Exit criteria: no legacy code accesses extracted tables, no shared-schema writes remain, restore/rollback rehearsals pass.

## Current repository findings

- Current implementation: one Go API process in `cmd/api/main.go`.
- Current persistence: shared application PostgreSQL pool; separate Blnk PostgreSQL is already documented.
- Existing domain packages: auth, currency policies, fees, KYC, ledger adapter, limits, partners, paylinks, phone verification, purchases, reconciliation, settlements, statements, synthetic funding, transfers, wallets, recipients, and platform infrastructure.
- Existing migration history: 46 SQL migration files through 0046. Migration 0046 introduces the domain-event outbox and Paylinks aggregate version. Do not replay all migrations in every service; create per-context baselines and preserve immutable audit/financial records.
- Existing ADR 0001 chose a modular monolith for the initial stage. ADR 0002 defines microservices as the target while keeping incremental extraction as the migration strategy.

## Explicit non-goals in this plan

- No CI workflow execution.
- No production deployment or infrastructure changes.
- No live-money activation or real payment rails.
- No automatic deletion of legacy tables or old service code.
- No Blnk ledger replacement or second balance engine.


## Phase 1 implementation progress

- Added `internal/architecture/boundaries_test.go` with static checks that platform infrastructure does not import domain packages and internal packages do not import the `cmd` composition root.
- Added `docs/architecture/boundary-tests.md` documenting the guard and its current scope.
- Verification status: the focused Go test has not been executed in this GitHub-only step. Treat the guard as implemented but unverified until `go test ./internal/architecture` runs in a Go 1.25.3 environment.
- Domain-to-domain import inventory, SQL/table ownership inventory, and the broader Phase 1 controls remain open. No runtime behavior or database schema was changed.


## Phase 1 schema-coupling progress

- Added `docs/architecture/data-ownership-inventory.md` with an initial logical owner map for confirmed tables and concrete cross-context foreign-key coupling observed in representative migrations.
- Confirmed the repository has 45 ordered SQL migrations (`0001`–`0045`). This is not yet a complete schema/query audit: the inventory explicitly marks unverified tables and unresolved audit ownership.
- Key blockers recorded: shared `wallet_users` foreign keys, merchant purchase/refund references to wallets and versioned policies, settlement/payout references across merchant workflow records, and paylink event ownership.
- No schema, migration, application query, or runtime behavior was changed. No database split is approved by this inventory.
- Next gate: complete the migration-wide DDL and Go query read/write inventory, then define a removal strategy for every cross-context foreign key before choosing the first service to extract.


- Added a sampled query-level dependency matrix to `docs/architecture/data-ownership-inventory.md` after inspecting the PostgreSQL stores for statements, reconciliation, settlements, purchases, transfers and currency policies. It confirms direct cross-context SQL reads in statements, reconciliation and settlements; these packages cannot yet be extracted by simply moving their tables.


## Phase 1 event-contract progress

- Added `docs/architecture/event-contracts.md` defining the versioned event envelope, candidate event catalog, producer-owned transactional outbox, consumer-owned inbox, delivery/retry semantics, privacy controls, and Blnk/financial workflow constraints.
- Added ADR 0003, `docs/adr/0003-event-delivery-and-transactional-outbox.md`, accepting the architecture direction while explicitly deferring runtime implementation and broker selection.
- Repository inspection confirmed domain stores create and commit their own pgx transactions. Some workflows also coordinate local PostgreSQL transitions with remote Blnk operations. The existing migration 0014 outbox is specific to reconciliation notifications and is not a generic event outbox.
- At that point, no generic event runtime had been implemented. The subsequent transactional outbox pilot below now provides the first producer-side append path; broker delivery and consumer inbox remain deferred.
- No business behavior, financial semantics, or database schema changed. No tests or CI were run.


## Phase 1 transactional outbox pilot progress

- Added `internal/platform/events` with a versioned event envelope, validation, ID generation, and a transaction-scoped `Append` operation. The operation accepts the caller's existing `pgx.Tx`-compatible executor and never opens or commits a transaction.
- Added migration `0046_domain_event_outbox.sql` with unique event IDs, per-aggregate version uniqueness, JSON object checks, publication state/lease constraints, and due/aggregate indexes. Existing reconciliation notification outbox remains unchanged.
- Integrated the pilot into demo-only Paylinks creation, terminal state transitions, and automatic expiry. The aggregate version and event append are persisted in the same transaction as the existing paylink state and timeline updates.
- Added unit tests for event-envelope validation and an opt-in PostgreSQL integration test covering rollback, commit visibility, and duplicate event IDs using a temporary table. Tests have not been executed; the integration test requires `APP_DATABASE_URL`.
- No dispatcher, broker, inbox, retry worker, or production event consumer exists yet. No financial transfer, purchase, Blnk, settlement, or payout workflow was modified.
- Verification status: code and SQL were reviewed from GitHub file contents only. Formatting, compilation, migration execution, and tests remain unverified. Next gate is to run the focused Go tests and apply migration 0046 to a disposable PostgreSQL database before extending the pilot.
