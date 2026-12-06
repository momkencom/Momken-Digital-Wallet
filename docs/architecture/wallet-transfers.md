# Wallet transfer service

Phase 04 introduces the internal transfer application service and its durable idempotency record.

## Current boundary

- The transfer service is not registered as an HTTP route. The API does not yet have authenticated actor identity or a wallet ownership implementation, so exposing a public transfer endpoint would be unsafe.
- An `Authorizer` must resolve both wallet IDs to Blnk balance IDs after verifying the actor's access. Client-supplied Blnk balance IDs are never accepted.
- The application PostgreSQL database stores request/workflow metadata and the Blnk reference, not authoritative balances.
- A unique constraint on `(actor_id, idempotency_key)` makes reservations durable. The request fingerprint rejects reuse of a key for a different transfer.
- The Blnk reference is generated before the ledger request and stored with the reservation. Recovery always reuses that reference.
- A lost create response is resolved by looking up the same reference. If the outcome remains uncertain, the operation is marked `unknown`; callers must retry with the same idempotency key.
- Blnk `QUEUED` maps to application `pending`, never `applied`. Only an authoritative `APPLIED` ledger state can map to `applied`.

## Migration

Apply `migrations/0001_wallet_transfers.sql` to the application database before constructing the Postgres store. The migration is intentionally separate from Blnk's database. No database migration was applied to the development host as part of this phase.

## Not yet enabled

This phase does not expose an HTTP endpoint, create customer wallets or balances, provision Blnk identities, reconcile pending transfers, or process webhooks. Those require the authentication/ownership model and signed webhook verification. Until those are complete, this service remains an internal application boundary and no real-money functionality is enabled.

All development and automated test amounts are synthetic.
