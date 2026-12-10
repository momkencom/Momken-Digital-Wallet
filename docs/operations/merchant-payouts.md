# Merchant payout orchestration

## Current release boundary

Migration `0042_merchant_payout_orchestration.sql` and the admin API provide a controlled payout-request workflow. This is orchestration only: no provider adapter is configured, no Blnk transfer is created, and no funds are moved. `execution_enabled` is always `false`.

## Eligibility

A payout request can be created only when:

- The settlement batch is approved.
- The newest reconciliation run for that batch is `matched`.
- The beneficiary reference identifies a `verified` beneficiary belonging to the same merchant.
- The amount, currency, and precision are copied from the immutable settlement batch.

Beneficiary references are opaque provider tokens. Raw bank account numbers, IBANs, and routing details are not stored in these tables. Beneficiary enrollment and verification must be completed through an approved provider-backed process before payout requests can be used operationally.

## Maker-checker lifecycle

1. An administrator creates a request with an `Idempotency-Key`; it starts as `pending_approval`.
2. A different active administrator approves it; it becomes `queued`.
3. `processing`, `paid`, `failed`, and `unknown` are reserved for a future provider adapter. Database guards currently reject all execution transitions.
4. Payout events are append-only. Payout financial snapshots and source reconciliation references are immutable.

## Admin API

- `GET /v1/admin/merchant-payouts`
- `POST /v1/admin/merchant-payouts`
- `GET /v1/admin/merchant-payouts/{id}`
- `POST /v1/admin/merchant-payouts/{id}/approve`

Permissions: `admin.merchant_payouts.read`, `admin.merchant_payouts.manage`, and `admin.merchant_payouts.approve`.

## Release gates before real execution

Do not enable provider execution until beneficiary enrollment/verification, provider credentials, signed callback verification, idempotent provider submission, timeout/unknown recovery, reconciliation of provider payout references, operational limits, and explicit production approval are implemented and tested. Never retry an ambiguous provider result as a new transfer.
