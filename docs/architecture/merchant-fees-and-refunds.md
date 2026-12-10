# Merchant fees and fee-aware refunds

## Policy governance

- Policies are versioned independently for YER, SAR, and USD. Draft terms are immutable; a new version is required to change rates, fixed amounts, minimums, maximums, rounding, or the platform fee balance.
- A maker cannot approve their own draft. Approval verifies that the configured fee balance exists in the configured Blnk ledger and uses the same currency.
- Only an approved, effective policy is used. If no policy is active or the approved policy is disabled, the purchase fee is zero.
- Fees are calculated in integer minor units only. Percentage fees use basis points and floor rounding; minimum and maximum bounds are applied after the percentage plus fixed fee. A fee equal to or greater than the gross purchase is rejected.

## Purchase posting

The customer is debited the gross purchase amount. When the fee is positive, Blnk receives one inflight split with exact destination legs: merchant net proceeds and the platform fee balance. The split is atomic so the merchant and fee legs cannot settle partially. The application persists the fee amount, merchant net amount, policy version, and fee balance on the immutable purchase reservation before calling Blnk. Idempotent retries reuse that allocation even if the active fee policy later changes.

## Refund posting

Refunds reverse the original purchase allocation, not the current fee policy. Partial refunds use cumulative proportional allocation in integer units:

`cumulative_fee_refund = floor(cumulative_gross_refunded * original_fee / original_gross)`

The next refund's fee share is the new cumulative fee refund minus previously reserved fee refunds. The final refund receives any remaining fee units, ensuring the complete refund exactly reverses the original merchant proceeds and platform fee without rounding drift.

When a refund includes a fee share, Blnk receives one atomic multi-source inflight split: merchant net proceeds plus the platform fee balance fund the gross customer credit. If the fee share is zero, the merchant balance alone funds the refund. Initiating, pending, applied, and unknown refunds reserve both gross and fee amounts; rejected refunds release their reservation. Financial allocation fields are immutable.

## Migrations and release gates

Apply migrations in lexical order. Migration 0036 adds fee policy governance and immutable purchase fee allocation. Migration 0037 adds immutable fee-aware refund allocation and its constraints. The API fails closed unless migrations 0035, 0036, and 0037 are present. The API does not apply migrations automatically.

Before enabling an approved fee policy, verify the platform fee balance, currency, and ledger, and test purchases/refunds against Blnk in a non-production environment. No production migration, policy approval, or real-money transaction is performed by the development test suite.
