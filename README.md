# Momken Digital Wallet

A modular digital wallet platform for the Yemen market.

## Development safety

- Development uses simulated money only. No real deposits, withdrawals, settlement, or customer funds are enabled.
- Production money movement remains blocked pending legal/regulatory review, licensed provider agreements, and operational approval.
- Financial records are delegated to Blnk Finance; the application database stores product and workflow data only.

## Planned stack

- Backend: Go modular monolith
- Ledger: Blnk Finance Core
- Databases: PostgreSQL (application and Blnk isolated databases)
- Coordination: Redis
- Runtime: Docker Compose
- Mobile: Flutter customer, merchant, and agent apps
- Web: Next.js administration, merchant, and operations portals

## Phase 01

See `docs/architecture/overview.md` and `docs/operations/development.md` for the initial architecture and local development setup.

## Phase 05

Authentication and wallet ownership foundations are implemented in Go. See `docs/architecture/wallet-transfers.md` for trust boundaries and `docs/operations/development.md` for migration and API instructions. Authentication does not enable real-money movement.

## Administrator read APIs

The admin portal uses dedicated role-protected, read-only indexes for wallets and transfers. See [administrator read API contract](docs/architecture/admin-read-api.md). Customer endpoints remain owner-scoped; the admin console must not reuse them to enumerate customer records.

## Customer mobile API

The Flutter customer API contract is documented in [client API](docs/architecture/client-api.md). It covers authentication/session rotation, customer profile, wallets and posted balances, internal transfers, and statements. Posted balance reads require a dedicated read-only Blnk balance key; direct statement transaction history additionally requires a separate read-only transaction-filter key. Merchant refunds are purchase-linked, cumulative, idempotent, and reconciled separately. Refresh-token support requires migration 0018, statement-history indexes require migration 0034, and purchase refunds require migration 0035.
