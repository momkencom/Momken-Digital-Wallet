# Architecture Overview

## Initial architecture

Momken Digital Wallet starts as a modular monolith. Modules communicate through explicit application interfaces and domain events; they do not write into one another's tables.

- **Go API**: HTTP boundary, authentication (later phase), orchestration, validation, and provider adapters.
- **Application PostgreSQL**: customer, merchant, agent, KYC workflow, configuration, limits, provider references, idempotency records, and operational state.
- **Blnk Core**: financial source of truth for ledgers, balances, and double-entry transactions.
- **Blnk PostgreSQL**: dedicated database used only by Blnk.
- **Redis**: queue coordination and ephemeral application cache. Redis is not a financial source of truth.
- **Flutter**: customer, merchant, and agent mobile applications (later phases).
- **Next.js**: administration, merchant, and operations portals (later phases).

## Financial invariants

1. Never store an authoritative wallet balance in the application database.
2. Every financial command must have a stable idempotency key and a unique business reference.
3. Never mutate or delete posted ledger entries; correct them with compensating transactions.
4. A request is not successful merely because it was queued. Confirm its final ledger state.
5. Block overdrafts and enforce currency consistency.
6. Persist application-side operation state and the Blnk reference for reconciliation.
7. Development and automated tests use simulated money only.

## Currency model

Support YER, SAR, and USD as product currency codes. Currency precision and rounding rules must be explicit per currency and validated before a ledger operation. Technical support does not imply legal authorization to issue or exchange a currency.

## Production gate

Real-money functionality stays disabled until documented legal review, applicable licensing, provider contracts, safeguarding arrangements, AML/KYC policies, reconciliation operations, and incident procedures are approved.
