# Target Microservices Architecture

## Current-state assessment

The repository currently contains a Go modular monolith. `cmd/api/main.go` constructs the application modules in one HTTP process and shares one application PostgreSQL pool. Domain packages already provide useful extraction seams:

- `auth`, `phoneverification`
- `wallets`, `recipients`
- `transfers`, `purchases`, `paylinks`, `fees`, `ledger`
- `partners`
- `kyc`, `limits`, `currencypolicies`
- `settlements`, `reconciliation`, `statements`
- `syntheticfunding`
- `platform` infrastructure

The current system has 45 sequential SQL migrations through 0045. These migrations cannot simply be copied wholesale into every new service. Each extracted service must receive only its owned schema and a deliberate migration baseline.

## Logical topology

```mermaid
flowchart TB
  Clients[Mobile apps and web portals] --> Gateway[API Gateway / BFF]
  Gateway --> Identity[Identity & Access]
  Gateway --> Customer[Customer & Wallet]
  Gateway --> Payment[Payment Orchestration]
  Gateway --> Merchant[Merchant]
  Gateway --> Compliance[Compliance & Policy]
  Gateway --> Settlement[Settlement & Payout]
  Gateway --> Reporting[Statements & Reporting]

  Payment --> Blnk[(Blnk Finance - authoritative ledger)]
  Customer --> Events[(Event Bus)]
  Identity --> Events
  Payment --> Events
  Merchant --> Events
  Compliance --> Events
  Settlement --> Events
  Events --> Reporting
  Events --> Notify[Notifications]
  Events --> Settlement
  Events --> Merchant
```

The event bus is an infrastructure capability, not a business service. The gateway does not own domain state. Blnk remains outside the wallet service database boundary.

## Service responsibilities and ownership

| Service | Extracted modules / responsibilities | Owned data (initial target) |
|---|---|---|
| API Gateway | Route /v1 contracts, auth enforcement, rate limits, request/correlation IDs, compatibility routing | Gateway config only |
| Identity & Access | `auth`, `phoneverification`; credentials, access/refresh sessions, MFA, staff access | identities, credentials, sessions, OTP challenges, MFA factors |
| Customer & Wallet | `wallets`, `recipients`; profile, customer status, wallet ownership and provisioning references | customer profiles, wallet metadata, verified aliases, recipient lookup projections |
| Payment Orchestration | `transfers`, payment execution from `purchases`/`paylinks`, `ledger` adapter, idempotency | payment intents, transfer workflows, command idempotency, Blnk references, outbox/inbox |
| Merchant | `partners`, merchant profile/configuration, merchant-owned paylinks, purchase acceptance, fee policies | merchant/partner profiles, merchant configuration, paylinks, purchase orders, fee policies |
| Compliance & Policy | `kyc`, `limits`, `currencypolicies` | KYC cases/evidence metadata/reviews, policy versions, limit reservations |
| Settlement & Payout | `settlements`, merchant payout orchestration, settlement reconciliation | batches, items, beneficiaries, payout states/events, immutable reconciliation runs/findings |
| Statements & Reporting | `statements`, admin read models, customer/merchant operational projections | read-only projections and statement query metadata; no authoritative balances |
| Notifications | WhatsApp/SMS/email delivery adapters and preferences | delivery attempts, templates, preferences, provider receipts |
| Ledger | Existing Blnk Finance deployment | Blnk-owned ledger database and journal |

A service may temporarily remain inside the monolith while its data ownership and contract are prepared. The table describes final ownership, not permission for multiple services to write the same table.

## Communication

### Synchronous APIs

Use HTTP/JSON with OpenAPI contracts for client-facing and initial internal calls. Internal endpoints must authenticate service identities, authorize scopes, enforce deadlines, validate payloads, and propagate correlation/causation IDs.

Synchronous calls are appropriate when the caller needs an immediate decision:
- Identity validates a token/session.
- Customer & Wallet validates wallet ownership and recipient eligibility.
- Compliance returns a policy decision or a reservation result.
- Payment Orchestration returns a durable accepted/pending/final workflow state.
- Blnk is queried for authoritative transaction status and balance snapshots.

Do not chain unbounded synchronous calls. Set per-hop timeouts, bounded retries for safe reads, circuit breakers, bulkheads, and explicit unavailable responses.

### Asynchronous events

Use versioned events for state propagation and long-running work. Initial event families:

- identity.customer-registered.v1
- identity.phone-verified.v1
- customer.wallet-provisioned.v1
- compliance.kyc-status-changed.v1
- compliance.limit-reserved.v1
- payment.transfer-accepted.v1
- payment.transfer-applied.v1
- payment.transfer-rejected.v1
- payment.transfer-unknown.v1
- merchant.purchase-created.v1
- merchant.paylink-created.v1
- settlement.batch-approved.v1
- settlement.payout-status-changed.v1
- reconciliation.run-completed.v1
- notification.delivery-failed.v1

Events are immutable facts, not remote procedure calls. Never emit payment.transfer-applied until Blnk's verified terminal state is APPLIED. Do not include secrets, full identity documents, full phone numbers, or unnecessary PII in event payloads.

### Reliability patterns

- Transactional outbox in each producer's own database.
- Consumer inbox/deduplication with unique event_id.
- At-least-once delivery with idempotent handlers.
- Exponential backoff with jitter, bounded retry, dead-letter queue, replay tooling, and alerting.
- Saga state persisted by the orchestrating service.
- Financial uncertainty transitions to an explicit unknown/reconciliation-required state; never blind retry or auto-compensate.

## Financial invariants

1. Blnk remains the only ledger and authoritative balance source.
2. Use integer precise amounts plus explicit currency precision; never floating point.
3. Every money-moving command has a stable idempotency key and business reference.
4. A queued/unknown operation is not success.
5. Posted ledger entries are immutable; corrections are compensating transactions with authorization and audit.
6. Wallet ownership and customer authorization are checked by the owning service, not inferred from caller-supplied Blnk IDs.
7. Payment workflows persist enough references to reconcile application state against Blnk.
8. Statements never derive balances from an incomplete or eventually consistent event projection.
9. Synthetic-only development and test money remains enforced.

## Data ownership and migration

- Give each service a distinct database/schema and least-privilege DB role.
- Do not permit cross-service reads of private tables.
- Move data using a controlled snapshot/backfill followed by outbox-based change capture from the old owner.
- Verify row counts, checksums, constraints, financial references, and sampled business invariants before cutover.
- Freeze writes briefly or use a proven CDC/outbox catch-up protocol at cutover.
- Switch API routing only after read parity and command parity are demonstrated.
- Keep a tested rollback route until the old path is proven unused.
- Delete legacy tables only in a later separately approved contract phase.

## Platform and security baseline

- Workload identity and service-to-service authentication; short-lived credentials where supported.
- Per-service secrets and Blnk least-privilege scopes; never distribute the Blnk master key.
- TLS for all network boundaries.
- OpenTelemetry traces, metrics, and structured logs with trace/correlation IDs.
- Redaction of credentials, OTPs, access tokens, identity evidence, and sensitive payment data.
- Health/readiness endpoints, graceful shutdown, resource limits, and independent deployment/rollback.
- Contract tests, consumer-driven compatibility tests, integration tests, migration tests, and failure-injection tests.
- Separate synthetic development/test ledger and production credentials.

## Initial deployment topology

Start with a small number of deployable units rather than one container per module:
1. Gateway.
2. Identity & Access.
3. Customer & Wallet.
4. Payment Orchestration.
5. Merchant.
6. Compliance & Policy.
7. Settlement & Payout.
8. Statements & Reporting.
9. Notifications worker.

Blnk, PostgreSQL instances/databases, Redis, and the event broker are independently operated infrastructure. Consolidate stateless services only if deployment isolation remains explicit. Do not deploy all services until the extraction phase has established ownership and observability.
