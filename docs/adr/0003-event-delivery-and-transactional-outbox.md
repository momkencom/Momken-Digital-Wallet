# ADR 0003: Versioned Events with Transactional Outbox and Inbox

- Status: Accepted as an architectural direction; implementation deferred
- Date: 2026-12-12
- Deciders: Wallet platform engineering
- Related: ADR 0002, `docs/architecture/event-contracts.md`

## Context

The wallet is evolving from a Go modular monolith toward independently deployable bounded contexts. Cross-context reads currently exist in PostgreSQL stores. Reliable asynchronous integration is needed for projections, statements, reconciliation, and future service extraction.

The repository currently uses pgx transactions local to individual stores. Migration `0014_reconciliation_notification_outbox.sql` implements a purpose-specific notification queue, not a general domain-event mechanism. Some payment workflows also coordinate local PostgreSQL state with Blnk Finance, which cannot participate in the same PostgreSQL transaction.

## Decision

Adopt versioned, domain-owned integration event contracts with a transport-neutral envelope. Use a transactional outbox in each producer's own database and a transactional inbox in each consumer's database.

Delivery is at-least-once. Consumers must be idempotent. Aggregate versions provide per-aggregate ordering checks. Sagas persist cross-context workflow progress. No distributed database transaction or cross-service database join is permitted.

The event transport is deliberately not selected in this ADR. A broker/transport can be selected when throughput, operational capability, deployment topology, and replay requirements are measured.

## Consequences

### Positive

- A committed local state change cannot be lost independently of its outbox record once both are written in the same transaction.
- Consumers can recover from duplicate delivery through inbox uniqueness and idempotency.
- Producer and consumer databases remain independently owned.
- Event contracts decouple read models and future service extraction from direct SQL dependencies.

### Trade-offs

- Delivery is at-least-once, not exactly-once.
- Outbox dispatch, inbox processing, retries, leases, dead-letter handling, replay, and schema compatibility require operational ownership.
- Aggregate ordering and version-gap handling must be implemented by producers and consumers.
- Event payloads create long-lived contracts and require privacy/data-retention governance.

### Explicit non-goals

- This ADR does not authorize immediate database splitting or service extraction.
- It does not implement a broker, shared event bus, outbox/inbox tables, dispatcher, or consumer.
- It does not convert the reconciliation notification outbox into a domain-event outbox.
- It does not make Blnk calls atomic with PostgreSQL.
- It does not change ledger, balance, idempotency, settlement, or real-money behavior.

## Implementation gates

1. Inventory each command's transaction boundary and Blnk side effects.
2. Introduce a transaction-scoped persistence seam; outbox append must receive the command's existing transaction.
3. Prove atomicity and rollback using PostgreSQL integration tests.
4. Pilot a low-risk event and consumer projection.
5. Add financial events only after explicit state-machine and reconciliation review.
6. Select and operate a transport only after measured requirements are available.

## Rejected alternatives

- **Publish directly after commit:** a process crash between commit and publish loses the event.
- **Publish before commit:** consumers can observe a fact for a transaction that later rolls back.
- **Write outbox in a separate transaction:** recreates the dual-write failure window.
- **Assume exactly-once delivery:** broker acknowledgements and database commits cannot generally form one atomic operation; idempotency is required.
- **Use the existing notification outbox:** its schema and lifecycle are coupled to reconciliation alert delivery and do not represent domain event contracts.
