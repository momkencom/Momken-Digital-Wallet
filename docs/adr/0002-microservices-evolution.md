# ADR 0002: Evolve the Wallet Platform to Microservices

- Status: Accepted
- Date: 2026-12-12
- Supersedes: ADR 0001 as the long-term target; the modular monolith remains the migration starting point.

## Context

The platform has mature business capabilities across identity, customer wallets, transfers, merchant payments, KYC, limits, settlements, payouts, reconciliation, and statements. The current Go API wires these modules into one process and uses a shared application PostgreSQL database. Blnk Finance is the authoritative double-entry ledger and remains an external financial system of record.

The original modular-monolith decision optimized early delivery and financial consistency. The current evolution request establishes independently deployable services as the target architecture. A big-bang rewrite or simultaneous dual-write migration would increase financial and operational risk.

## Decision

Adopt a domain-oriented microservices architecture through incremental strangler extraction.

1. Each service owns its bounded context, application data, schema/migrations, API contract, deployment lifecycle, and operational SLO.
2. No service reads or writes another service's private tables. Cross-service data is obtained through versioned APIs, events, or explicitly owned read projections.
3. Blnk remains the sole authority for ledger entries, posted balances, and financial transaction state. No new service may create a shadow ledger or authoritative balance.
4. Financial commands require stable idempotency keys, unique business references, durable workflow state, and reconciliation. A queued or ambiguous Blnk result is never presented as completed.
5. Use synchronous HTTP APIs for request/response validation and queries; use versioned domain events for asynchronous propagation. Use transactional outbox/inbox patterns for reliable event delivery.
6. Use Saga orchestration for multi-service workflows. Compensation for a posted financial operation is a new, authorized compensating ledger transaction; never delete or mutate posted entries.
7. Keep the public /v1 API compatible during extraction. Route existing endpoints through the edge gateway to either the legacy monolith or an extracted service until migration is complete.
8. Migrate data with expand/contract changes and verified backfills. Do not dual-write business records. Do not cut over a financial workflow until parity, idempotency, reconciliation, rollback, and operational controls pass.
9. Development and automated tests remain synthetic-money only. Real-money movement remains blocked until the existing legal, regulatory, provider, safeguarding, and operational gates are explicitly approved.

## Initial bounded contexts

- Edge Gateway: authentication enforcement, routing, quotas, request IDs, API compatibility; no business data ownership.
- Identity & Access: customer/staff identities, credentials, sessions, MFA, phone-verification challenges.
- Customer & Wallet: customer profiles, wallet ownership, wallet provisioning metadata, recipient resolution. It does not own balances.
- Payment Orchestration: transfers, purchase payment intents, paylink payment execution, idempotency, payment workflow state, and the Blnk adapter boundary.
- Merchant: merchant/partner onboarding, merchant profiles, paylinks as merchant-owned resources, purchase acceptance, merchant configuration and fee policy.
- Compliance & Policy: KYC cases/reviews, transaction limits and reservations, currency policy and compliance decisions.
- Settlement & Payout: settlement batches/items, beneficiaries, payout orchestration, immutable reconciliation runs and findings.
- Statements & Reporting: customer statements and operational read projections; authoritative balance snapshots are read from Blnk and are never calculated from a partial event feed.
- Notifications: delivery adapters and notification preferences; delivery is asynchronous and cannot determine financial success.

These are initial extraction boundaries, not a requirement to deploy every context on day one. Avoid splitting a bounded context into one service per Go package.

## Data and integration rules

- One owning service per business aggregate and write model.
- Separate PostgreSQL database/schema credentials per service; schema ownership is enforced by database permissions.
- Redis is cache/ephemeral coordination only, never financial truth.
- Event envelope includes event_id, event_type, event_version, occurred_at, producer, aggregate_id, correlation_id, causation_id, and payload.
- Consumers are idempotent and persist inbox/deduplication state.
- Producers write domain state and outbox rows in one local database transaction.
- API contracts are OpenAPI-first and backward compatible; internal APIs may use HTTP/JSON initially. Introduce gRPC only where measured latency/typing needs justify it.
- No distributed database transactions or cross-service SQL joins.

## Consequences

Positive:
- Independent scaling, deployment, ownership, and failure isolation.
- Clear data ownership and explicit service contracts.
- Incremental migration without requiring a risky platform rewrite.

Costs and risks:
- More operational components, network failure modes, observability requirements, and deployment automation.
- Eventual consistency for cross-service read models.
- Requires mature contract testing, reconciliation, incident response, and platform engineering.

## Rollout guardrails

No production cutover, real-money enablement, destructive migration, secret rotation, CI workflow execution, or deployment is authorized by this ADR alone. Each requires its own release approval.
