# Event Contracts and Delivery Semantics

Status: Proposed contract standard; not yet implemented as a shared runtime.
Scope: the current modular monolith and its gradual microservice extraction.
Financial authority: Blnk Finance remains the sole authoritative ledger and balance source.

## 1. Design rules

1. Events describe facts that have already committed; they are not commands.
2. A producer owns its event type, schema, compatibility policy, and publication.
3. Event creation must be committed atomically with the producer's business-state change.
4. A consumer must tolerate duplicate delivery and process an event idempotently.
5. Ordering is guaranteed only within an aggregate stream, not globally.
6. Events contain stable identifiers and the minimum data needed by consumers; avoid copying PII or secrets.
7. Cross-service consumers use APIs or projections, not database joins or foreign keys.
8. Events do not replace synchronous authorization, policy decisions, or Blnk transaction outcomes.
9. No consumer may infer an authoritative balance from an event stream.
10. Transport is an adapter. Domain contracts must not depend on Kafka, NATS, Redis Streams, or a vendor SDK.

## 2. Envelope

Every integration event uses this logical envelope:

| Field | Type | Requirement | Meaning |
|---|---|---|---|
| event_id | UUID/string | required | Globally unique immutable event identity |
| event_type | string | required | Namespaced event name, e.g. `wallet.transfer.reserved` |
| schema_version | integer | required | Positive version of the payload schema |
| occurred_at | RFC 3339 UTC timestamp | required | Time the domain fact occurred |
| producer | string | required | Stable producer/service identifier |
| aggregate_type | string | required | Aggregate kind |
| aggregate_id | string | required | Stable aggregate identifier |
| aggregate_version | integer | required | Monotonic version within the aggregate |
| correlation_id | string | required | End-to-end workflow/request correlation |
| causation_id | string | optional | Event or command that caused this fact |
| payload | object | required | Event-specific, versioned data |
| metadata | object | optional | Non-sensitive tracing and operational metadata |

The envelope is a logical contract, not a commitment to a particular wire encoding. JSON is the initial interoperability format. Timestamps are UTC. Monetary values are decimal strings with an explicit currency and precision; never encode money as floating-point numbers.

### Example

```json
{
  "event_id": "0195f8d2-9a2b-7c31-a7c4-6a0d2f11c701",
  "event_type": "wallet.transfer.reserved",
  "schema_version": 1,
  "occurred_at": "2026-01-15T10:30:00Z",
  "producer": "payment-orchestration",
  "aggregate_type": "wallet_transfer",
  "aggregate_id": "trf_01JEXAMPLE",
  "aggregate_version": 1,
  "correlation_id": "req_01JEXAMPLE",
  "causation_id": null,
  "payload": {
    "transfer_id": "trf_01JEXAMPLE",
    "actor_id": "usr_01JEXAMPLE",
    "source_wallet_id": "wal_source",
    "destination_wallet_id": "wal_destination",
    "amount": "125.50",
    "currency": "YER",
    "amount_precision": 2,
    "status": "reserved"
  },
  "metadata": {
    "traceparent": "00-..."
  }
}
```

The example is illustrative only. IDs are synthetic. Production payloads must be reviewed for privacy, authorization, and data minimization before registration.

## 3. Naming and versioning

- Event names are lowercase dot-separated facts: `<domain>.<aggregate>.<past-tense-fact>`.
- Examples: `wallet.transfer.reserved`, `merchant.purchase.completed`, `merchant.paylink.expired`, `settlement.batch.created`.
- Do not reuse an event name for a different meaning.
- Additive optional fields may be introduced only when old consumers can safely ignore them.
- A breaking payload change requires a new schema version and a documented migration window. If semantic meaning changes, introduce a new event type.
- Producers publish a schema registry/catalog entry with owner, purpose, payload schema, classification, retention, compatibility, and consumers.
- Unknown event types and unsupported schema versions are quarantined; they are not silently coerced.

## 4. Initial event catalog (candidates, not yet emitted)

| Candidate event | Owning context | Aggregate | Intended consumers |
|---|---|---|---|
| `identity.user.registered` | Identity & Access | user | Customer & Wallet, compliance projections |
| `wallet.account.provisioned` | Customer & Wallet | wallet | Payment Orchestration, Statements |
| `wallet.transfer.reserved` | Payment Orchestration | transfer | Statements, reconciliation projections |
| `wallet.transfer.status_changed` | Payment Orchestration | transfer | Statements, customer notifications |
| `merchant.purchase.reserved` | Merchant | purchase | Payment Orchestration, Statements |
| `merchant.purchase.completed` | Merchant | purchase | Settlement & Payout, Statements |
| `merchant.purchase.refunded` | Merchant | purchase/refund | Settlement & Payout, Statements |
| `merchant.paylink.created` | Merchant | paylink | Merchant read models, notifications |
| `merchant.paylink.status_changed` | Merchant | paylink | Merchant read models, Statements |
| `compliance.kyc.status_changed` | Compliance & Policy | KYC case | Identity, Merchant |
| `settlement.batch.created` | Settlement & Payout | settlement batch | Merchant, Statements |
| `settlement.payout.status_changed` | Settlement & Payout | payout | Merchant, Statements |

This catalog is a planning inventory except for the two Paylinks events now emitted by the demo-only pilot: `merchant.paylink.created` and `merchant.paylink.status_changed`. The pilot payload contains the paylink ID, status, minor-unit amount, currency, and demo flag. Other listed events are not yet emitted and need concrete payload contracts and owner approval before implementation.

## 5. Transactional Outbox

The outbox is owned by each producer service and stored in the same database as that producer's business state.

Minimum logical columns:

- `event_id` primary key
- `event_type`, `schema_version`, `producer`
- `aggregate_type`, `aggregate_id`, `aggregate_version`
- `occurred_at`, `correlation_id`, nullable `causation_id`
- `payload` JSONB
- `created_at`, nullable `published_at`
- `attempts`, `next_attempt_at`, nullable `lease_until`
- `last_error`

Required indexes include a due-publication index and an aggregate ordering index. A unique constraint protects event identity; a producer must also prevent duplicate aggregate-version facts where the domain contract requires it.

### Atomic write rule

A business command that changes aggregate state must, using one PostgreSQL transaction:

1. Validate and lock the aggregate according to existing domain rules.
2. Apply the business-state transition.
3. Increment the aggregate version.
4. Insert the corresponding immutable outbox event.
5. Commit once.

If the outbox insert fails, the business transition rolls back. If the transaction rolls back, no event becomes publishable.

A background dispatcher claims due rows with a lease (for example, `FOR UPDATE SKIP LOCKED`), publishes them, and records broker acknowledgement. A crash after broker acknowledgement but before marking the row published can cause redelivery. This is expected: delivery is at-least-once, and consumers must deduplicate by `event_id`.

The dispatcher must not hold a database transaction open while waiting on network I/O. Claim/lease and completion are separate short transactions. Lease expiry enables recovery after worker failure. Retry uses bounded exponential backoff with jitter; exhausted events move to a dead-letter state and alert operators. Replay is audited and does not mutate the original event.

## 6. Transactional Inbox

Each consumer owns an inbox table in its own database:

- `consumer_name`
- `event_id`
- `event_type`, `schema_version`
- `received_at`
- `processed_at`
- `status` (received, processing, processed, retryable_failure, dead_letter)
- `attempts`, `last_error`
- optional payload reference or payload JSONB, subject to retention/classification policy

Use a unique constraint on `(consumer_name, event_id)`.

Consumer handling:

1. Validate envelope and schema version.
2. Insert the inbox record with `ON CONFLICT DO NOTHING`.
3. In one local transaction, apply the projection/business effect and mark the inbox record processed.
4. If the event was already processed, acknowledge it without repeating the effect.
5. Retry transient failures; quarantine invalid or unsupported messages.
6. For external side effects, use a separate idempotency key at the external boundary. An inbox transaction cannot make a remote API call atomic.

For ordered aggregate projections, store the last applied aggregate version. Reject or defer gaps; ignore already-applied versions. Do not assume broker partitioning alone eliminates duplicate or out-of-order delivery.

## 7. Reliability and security

- Delivery guarantee: at-least-once; never promise exactly-once end-to-end.
- Idempotency: event ID plus domain-specific uniqueness constraints.
- Ordering: per aggregate, enforced by aggregate version and consumer cursor.
- Poison messages: quarantine with reason and operator-visible diagnostics.
- Replay: explicit permission, audit record, bounded scope, and documented projection rebuild procedure.
- Observability: publish lag, oldest pending age, attempts, dead-letter count, consumer lag, duplicate count, schema failures.
- Security: authenticate producers/consumers, authorize event subscriptions, encrypt transport and storage, redact logs, and classify payload fields.
- Retention: define separately for outbox, inbox, broker, and audit data; do not delete pending or legally held records.
- PII: prefer references over names, phone numbers, identity documents, or raw KYC evidence.

## 8. Financial and workflow boundaries

- Blnk Finance remains authoritative for ledger entries and balances.
- An event that says a transfer was requested or reserved is not proof of a posted ledger transaction.
- Emit a ledger-related fact only after the corresponding Blnk operation has reached the domain-defined confirmed state and the local transition has been persisted. Where Blnk and PostgreSQL cannot share a transaction, use a persisted workflow/state machine and reconciliation; do not pretend the outbox makes the remote Blnk call atomic.
- Never publish a balance as authoritative. Publish transaction references and status facts; consumers obtain balances from the authorized balance source.
- Multi-context workflows use persisted Sagas with explicit states, timeouts, idempotent steps, and compensating actions where valid. Financial compensation is a new ledger operation, never deletion or mutation of a posted entry.
- No distributed database transactions and no cross-service foreign keys.

## 9. Current repository integration gap

The current application uses `pgxpool.Pool` and domain stores that begin and commit their own `pgx.Tx` instances. Some flows call Blnk between local state transitions. The existing `wallet_reconciliation_notification_outbox` in migration `0014` is a notification-delivery queue tied to reconciliation alerts; it remains separate.

A transaction-scoped append primitive now exists in `internal/platform/events`: it accepts the caller's existing transaction and never opens or commits one. Migration `0046` adds `wallet_event_outbox`. The demo-only Paylinks create/status-transition/expiry paths append their events using the same transaction as the aggregate update. The `wallet_paylinks.aggregate_version` is incremented on each state transition. An opt-in PostgreSQL integration test uses a temporary table to verify caller rollback, commit, and duplicate event-ID behavior.

This is an initial producer-side pilot, not a complete shared runtime. There is no dispatcher, broker, inbox, retry worker, replay tooling, or consumer yet. The integration test has been added but has not been executed. Before expanding the runtime:

1. Execute the Paylinks event/outbox integration tests against PostgreSQL and verify migration `0046` on a disposable database.
2. Add a lease-based dispatcher only after selecting an operational transport and defining retry/dead-letter runbooks.
3. Add an inbox only alongside a concrete consumer and its duplicate/order/idempotency tests.
4. For financial flows, map every state transition around Blnk and prove retry/reconciliation behavior before emitting externally consumed facts.
5. Keep the current notification outbox isolated.

No generic publisher, broker, outbox migration, inbox migration, or production event emission is implemented by this document.

## 10. Acceptance criteria before first production event

- [ ] Event owner, consumer list, classification, and schema are approved.
- [ ] Schema compatibility checks run in development.
- [ ] Aggregate version semantics are defined.
- [ ] Business state and outbox event share one database transaction.
- [ ] Rollback test proves neither record persists on failure.
- [ ] Dispatcher handles lease expiry, retries, duplicates, and dead-lettering.
- [ ] Consumer inbox and business effect commit atomically.
- [ ] Duplicate and out-of-order delivery tests pass.
- [ ] PII and financial data review is complete.
- [ ] Dashboards, alerts, replay controls, and runbooks exist.
- [ ] Blnk authority and reconciliation invariants are preserved.
