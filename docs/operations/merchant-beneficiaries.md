# Merchant beneficiary onboarding

## Security boundary

This release accepts only opaque provider-issued beneficiary references. It does not accept or persist raw bank account numbers, IBANs, routing numbers, SWIFT codes, card data, or beneficiary documents. Provider credentials and raw financial destination data belong in a separately approved provider vault/onboarding integration, not in this service.

## Lifecycle

1. An active administrator submits a provider key and opaque provider reference with an `Idempotency-Key`. The record starts as `pending`.
2. A different active administrator verifies it with a controlled verification method (`provider_confirmation`, `document_review`, or `test_payout`) and an opaque evidence/case reference. The service records who verified it and when.
3. A verified reference can be disabled. It cannot be reactivated or edited. A changed destination must be submitted as a new beneficiary record and independently verified.
4. Submission, verification, and disable events are append-only. The beneficiary's provider reference, merchant ownership, maker, and idempotency fingerprint are immutable.

`test_payout` is an evidence classification only in this release. The API does not initiate a test transfer. Provider execution remains disabled.

## Admin API

- `GET /v1/admin/merchant-beneficiaries`
- `POST /v1/admin/merchant-beneficiaries`
- `GET /v1/admin/merchant-beneficiaries/{id}`
- `GET /v1/admin/merchant-beneficiaries/{id}/events`
- `POST /v1/admin/merchant-beneficiaries/{id}/verify`
- `POST /v1/admin/merchant-beneficiaries/{id}/disable`

Permissions: `admin.merchant_beneficiaries.read`, `admin.merchant_beneficiaries.manage`, and `admin.merchant_beneficiaries.verify`.

## Payout eligibility

A payout request can reference only a `verified` beneficiary that belongs to the same merchant as the approved settlement batch. Disablement blocks future payout requests. Before any future provider execution, the worker must re-check that the beneficiary is still verified and that the payout's latest reconciliation and approval remain valid.
