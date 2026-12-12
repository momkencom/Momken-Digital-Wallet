# Database Ownership and Coupling Inventory

Status: initial migration-derived inventory; not yet a complete query-level audit.

Scope reviewed:
- The repository currently contains 45 ordered SQL migrations (`0001` through `0045`).
- This document maps the tables that were explicitly inspected in representative migrations and records the cross-context foreign-key constraints that affect extraction.
- The inventory is a planning artifact. It does not authorize table moves, schema changes, or independent production writes.

## Proposed logical ownership

| Logical owner | Current tables observed | Notes |
|---|---|---|
| Identity & Access | `wallet_users`, `wallet_auth_sessions`, `wallet_staff_invitations`, `wallet_phone_otp_challenges`, `wallet_roles`, `wallet_permissions`, `wallet_role_permissions` | User identity and authentication records. RBAC and security audit ownership must be made explicit; avoid making every service depend on identity tables directly. |
| Customer & Wallet | `wallets`, recipient identifier/lookup tables, customer profile tables | Wallet metadata and customer-facing recipient directory. Blnk owns authoritative balances and ledger entries; this service must not become a shadow ledger. |
| Payment Orchestration | `wallet_transfers`, `wallet_synthetic_fundings` | Workflow/idempotency records only. Monetary truth remains in Blnk. |
| Merchant | `wallet_merchant_applications`, `wallet_merchants`, `wallet_merchant_points`, `wallet_purchases`, `wallet_purchase_refunds`, `wallet_paylinks`, `wallet_paylink_events`, `wallet_merchant_fee_policies`, `wallet_partner_applications` | Merchant profile, purchase acceptance, refund intent, payment links and fee policy. |
| Compliance & Policy | `wallet_currency_policies`, `wallet_transaction_limit_policies`, `wallet_transaction_limit_reservations`, `wallet_kyc_cases`, `wallet_kyc_reviews` | Policy and compliance records. Policy snapshots referenced by transactions must remain immutable/versioned. |
| Settlement & Payout | `wallet_reconciliation_runs`, `wallet_reconciliation_findings`, `wallet_reconciliation_schedule_runs`, `wallet_reconciliation_alerts`, `wallet_reconciliation_notification_recipients`, `wallet_reconciliation_notification_outbox`, `wallet_reconciliation_notification_attempts`, `wallet_merchant_settlement_batches`, `wallet_merchant_settlement_items`, `wallet_merchant_settlement_reconciliation_runs`, `wallet_merchant_settlement_reconciliation_items`, `wallet_merchant_payout_beneficiaries`, `wallet_merchant_payouts`, `wallet_merchant_payout_events` | Existing settlement, reconciliation and payout workflow state. Provider payout execution is not assumed to exist. |
| Statements & Reporting | No independently owned write tables confirmed in the inspected migrations | Statement history currently appears to be derived from transaction/ledger data; treat as read models/projections until a query-level audit proves otherwise. |
| Platform / shared governance (ownership unresolved) | `wallet_security_audit` | Decide whether this is a platform-owned append-only audit service or an identity-owned audit stream before extracting identity. Do not silently duplicate it. |

Table names above are limited to those confirmed in the inspected migration files. Later migrations and query code may add or change details; verify against the full schema before any migration.

## Confirmed coupling that blocks naive database-per-service extraction

1. **Shared identity foreign keys:** many contexts reference `wallet_users(id)` (OTP, currency policy governance, synthetic funding, reconciliation, merchant onboarding/purchases, KYC, limits, payout and audit records). Moving identity first while retaining database-level foreign keys would preserve a cross-service database dependency.
2. **Merchant-to-wallet/policy coupling:** purchases reference `wallets`, `wallet_merchants`, and `wallet_currency_policies`; refunds reference purchases, wallets and currency policy versions. These relationships must become stable IDs and API/event contracts before databases are separated.
3. **Settlement-to-merchant coupling:** settlement batches/items, reconciliation and payout workflows reference merchant, purchase-derived settlement records, beneficiary and payout records. Keep settlement/payout as a coordinated extraction boundary initially; do not split these tables merely to match service names.
4. **Paylink event coupling:** paylink event rows reference paylinks. They should move with the paylink aggregate or be emitted through an outbox; never split the event table from its owning aggregate without a reliable delivery contract.
5. **Policy version coupling:** transaction and refund records reference versioned currency/fee policy rows. Preserve the exact policy version used by each financial operation; do not resolve against the latest policy during replay.

## Extraction implications

- Begin with a schema/query inventory and classify every SQL read/write by owning module. A table's migration filename is not sufficient proof of ownership.
- Replace cross-context joins and foreign keys with opaque IDs, local read projections, and versioned contracts. Do this before physically moving tables.
- Keep one writer per aggregate during every migration phase. No dual writes.
- Introduce transactional outbox records in the same local transaction as the state change, then publish asynchronously with idempotent consumers and inbox deduplication.
- Identity extraction requires a deliberate user-reference strategy (stable subject IDs, service-local references, and a controlled backfill); do not distribute credentials or password hashes.
- Financial workflows continue to call Blnk through the existing adapter. No new service may persist an authoritative balance or ledger entry.

## Next audit required

- Enumerate all `CREATE TABLE`, `ALTER TABLE`, indexes, triggers and foreign keys across all 45 migrations.
- Search every repository SQL query and map table reads/writes to the owning Go package.
- Produce a complete table/column owner matrix and a cross-context FK list with a removal strategy for each FK.
- Verify statement/reporting queries against Blnk and local workflow records.
- Only then approve the first physical database split.

## Query-level read/write evidence sampled

A targeted review of six PostgreSQL store files found these table dependencies (the list is limited to the SQL references visible in those files):

| Go package | Tables referenced | Architectural implication |
|---|---|---|
| `internal/statements` | `wallets`, `wallet_users`, `wallet_merchants`, `wallet_purchases`, `wallet_purchase_refunds`, `wallet_transfers`, `wallet_synthetic_fundings` | Statements is a cross-context read model, not an isolated write-owning service today. Replace joins with projections or query APIs before splitting databases. |
| `internal/reconciliation` | `wallet_transfers`, `wallet_synthetic_fundings`, `wallet_purchases`, `wallet_purchase_refunds` | Reconciliation consumes workflow records from multiple contexts and must use stable references plus Blnk data. Prefer read projections/events rather than direct foreign-database SQL. |
| `internal/settlements` | `wallet_merchant_settlement_batches`, `wallet_merchants`, `wallet_users`, `wallet_merchant_settlement_items`, `wallet_security_audit`, `wallet_purchases`, `wallet_purchase_refunds` | Settlement currently crosses merchant profile, purchase/refund, identity and audit data. These reads are an extraction blocker. |
| `internal/purchases` | `wallet_purchases`, `wallet_merchant_points`, `wallet_merchants`, `wallet_users`, `wallets`, `wallet_security_audit` | Merchant purchase processing is coupled to wallet/customer and identity/audit records. |
| `internal/transfers` | `wallet_transfers`, `wallet_security_audit`, `wallets`, `wallet_users` | Transfer workflow uses wallet and identity references; convert them to stable IDs/contracts and keep authorization at the edge/service boundary. |
| `internal/currencypolicies` | `wallet_currency_policies`, `wallet_security_audit` | Policy storage is comparatively cohesive, but audit persistence remains shared. |

This confirms that package ownership and SQL ownership are not yet the same thing. In particular, statements, reconciliation and settlements are cross-context consumers. Their current joins should be preserved in behavior while their data access is redesigned around event-fed read models or explicit APIs.
