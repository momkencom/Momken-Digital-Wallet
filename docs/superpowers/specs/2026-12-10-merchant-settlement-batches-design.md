# Merchant settlement batches — design

## Intent
Calculate and approve merchant payable batches from applied wallet purchases and refunds. The outcome is an auditable internal payable record, not a payment or ledger transfer.

## Goals
- Aggregate merchant net proceeds and merchant-funded refunds per merchant/currency/cutoff.
- Preserve exact integer minor units, fee breakdown, original source IDs, references, and precision.
- Prevent duplicate allocation, support idempotent creation, and serialize concurrent batch creation.
- Require maker-checker approval and append-only audit evidence.
- Release source allocations only when a draft is cancelled.

## Non-goals and anti-goals
- No bank/mobile-money provider integration or Blnk funds movement.
- Never label a batch as paid or settled merely because it was approved.
- No currency netting, FX, tax, reserve, chargeback, payout-instruction, or scheduling logic.
- Never rewrite source purchase/refund financial records.

## Constraints
- Existing Go/PostgreSQL service patterns and wallet permission authorizer.
- PostgreSQL migration `0038` is additive and is not applied automatically by the API.
- All monetary values remain exact integer minor-unit strings/NUMERIC(78,0); one precision per batch.
- Admin-only operations with permission checks and a separate checker.
- No Docker in development; tests use isolated PostgreSQL schemas.

## Approaches
- Internal batch + dual approval (selected): no funds move; safest incremental settlement boundary with current integrations.
- Direct Blnk transfer to a clearing balance: deferred until a verified settlement balance/hold model and payout confirmation exist.
- External payout provider integration: deferred until provider/corridor/contract and credentials are selected.

## Data and workflow
- `wallet_merchant_settlement_batches`: merchant, currency, cutoff, precision, exact gross/fee/net totals, idempotency identity, maker/checker, status and timestamps.
- `wallet_merchant_settlement_items`: immutable purchase/refund source rows and exact signed merchant-net contribution; active allocation is unique per source record.
- Draft creation locks the merchant/currency scope, selects eligible applied sources at or before cutoff, rejects precision mismatch, and creates items and totals atomically.
- A positive net payable is required. Zero/negative net leaves sources unallocated for a later batch.
- `draft -> approved` requires a different admin. `draft -> cancelled` releases allocations. Approved means approved for a future payout process only; no payout is initiated.

## Security and audit
- `admin.merchant_settlements.read`, `.manage`, `.approve` permissions.
- Idempotency is scoped by actor and key; a changed request conflicts.
- Audit create/approve/cancel with actor and batch correlation ID.
- Financial columns are immutable; database partial unique index prevents active double allocation.

## Acceptance criteria
- Exact totals for purchases, fees, refunds, refund fees, and net payable.
- No cross-currency or mixed-precision batch.
- Concurrent batch creation cannot allocate the same source twice.
- Same idempotency request replays; changed payload conflicts.
- Maker cannot approve own batch; checker can approve once.
- Cancelling a draft releases all items atomically; approved batch cannot be cancelled.
- No Blnk call or money movement occurs in this module.
