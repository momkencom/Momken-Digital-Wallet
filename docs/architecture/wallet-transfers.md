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

## Phase 05 authentication and ownership boundary

- `wallet_users` stores normalized email, Argon2id password hash, a server-assigned role, and account status.
- `wallet_auth_sessions` stores only a SHA-256 fingerprint of a random opaque bearer token, its owner, expiry, and revocation time. Tokens expire after 12 hours.
- Registration, login, and logout write their durable security audit record in the same PostgreSQL transaction as the corresponding user/session state change.
- Public registration can create only `customer`. It cannot accept or elevate a role supplied by the client.
- `wallets` binds an application wallet to its owner and trusted Blnk balance ID. The transfer authorizer resolves both requested wallets and requires the same authenticated owner, active status, and same currency.
- The transfer service must receive the actor ID from the authenticated server context, never from a client-controlled request field.
- Migrations `0001_wallet_transfers.sql`, `0002_identity_wallets.sql`, and `0003_auth_sessions.sql` must be applied in order before API startup.

## Remaining production controls

The authentication endpoints are a foundation, not a complete production security program. Add abuse throttling and lockout policy, verified email recovery, MFA/step-up authorization for sensitive operations, operator provisioning and approval controls, session/device management, key rotation, and security monitoring before real customer funds are enabled. Wallet creation and Blnk balance provisioning are not exposed as public endpoints. Real-money use remains disabled pending qualified legal, compliance, security, licensing, and provider approvals.


## Phase 07 currency policy

Transfers now resolve precision and amount bounds from a versioned server-side currency policy. The request no longer supplies precision. A missing, unapproved, ineffective, malformed, or out-of-bounds policy rejects the transfer before wallet authorization or ledger posting. Policy version is stored with the transfer and participates in idempotency fingerprinting. See `currency-policies.md`.
