# Merchant settlement batches

## Intent
Provide a controlled, auditable calculation and approval workflow for merchant settlement obligations. A batch groups applied merchant purchases and applied purchase refunds by merchant, currency, and cutoff, then calculates the exact amount payable to the merchant.

## Decision and approaches

1. **Internal settlement batches with dual approval (selected).** Build immutable batch/item records from the application postings already recorded in PostgreSQL. Require a separate administrator to approve each draft. This creates a reliable clearing and audit boundary without pretending an external payout has happened.
2. **Move merchant funds directly to a Blnk settlement balance.** Deferred because the platform has no approved payout/settlement account model, hold-release contract, or bank/mobile-money confirmation path. Moving funds now would create a false settlement boundary.
3. **Integrate an external payout provider immediately.** Deferred because no payout provider, contract, credentials, settlement file format, or supported payout corridor has been selected.

## Scope

- One batch per merchant and currency, bounded by a UTC cutoff timestamp.
- Eligible sources are applied `wallet_purchases` and applied `wallet_purchase_refunds` not already allocated to an active batch.
- Purchase contribution is `merchant_net_amount`; refund contribution is the negative `merchant_net_amount` from the refund record. Fees are recorded separately for audit and are not subtracted a second time.
- Preserve exact integer minor-unit values and one amount precision per batch. Reject mixed precision.
- Create a draft with immutable item-level source references and totals; replay creation idempotently.
- Require maker-checker approval. The creator cannot approve their own batch.
- Allow cancellation of drafts only; cancellation releases item allocations so a later batch can include them.
- A batch is not a payout. Approval changes only settlement workflow records and audit events; it does not call Blnk, debit a merchant wallet, credit a clearing balance, or mark funds as paid.

## Calculation

`net_payable = sum(applied purchase merchant_net_amount) - sum(applied refund merchant_net_amount)`

Gross purchase/refund totals and their fee portions are retained as separate batch totals. A batch is created only when `net_payable > 0`. If eligible records net to zero or a negative value, no batch is created and the records remain eligible to be carried into a later cutoff. Different currencies are never netted. A precision mismatch fails closed.

## State and controls

- `draft -> approved` by a different administrator than the creator.
- `draft -> cancelled` by an authorized administrator; allocated items become released in the same database transaction.
- Approved batches cannot be cancelled or silently edited. A future payout integration must add its own idempotent initiation, provider callbacks, timeout recovery, and reconciliation before any funds are moved.
- Batch totals and item financial fields are immutable. The database prevents an item from being allocated to more than one active batch.
- All create, approve, and cancel actions are audited. Idempotency keys are scoped to the acting administrator.

## Explicit non-goals

No external bank/mobile-money payout, Blnk transfer, reserve withholding, tax withholding, FX conversion, chargeback netting, payout-instruction management, minimum payout threshold, holiday calendar, or automatic schedule is included in this phase. These require a payout partner, contract/rulebook, and separate controls.
