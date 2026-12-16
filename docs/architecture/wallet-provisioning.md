# Wallet provisioning with Blnk

## Ownership and data boundaries

- The application database owns the customer account, wallet IDs, wallet status, and provisioning workflow state.
- Blnk owns the identity record linked to ledger balances and remains the sole authority for monetary balances.
- Blnk receives the customer's verified phone number and stable opaque `momken_user_id` metadata reference. Email is optional in Blnk's identity API; phone-only customers must use `phone_number` and must never receive a fabricated email. Do not copy extra KYC or address data until the customer profile and consent requirements are defined.
- The Blnk balance ID is internal-only and is never returned by wallet APIs.

## Provisioning workflow

1. Authenticate the customer and require an active `customer` role.
2. Atomically claim the user's identity provisioning state from `not_started` to `creating`.
3. Create one Blnk individual identity with `momken_user_id` metadata and persist its identity ID. Use the registered email when present; otherwise send the verified E.164 phone number with no `email_address` field.
4. For each supported currency (YER, SAR, USD), create a frozen local wallet row in `pending` state and atomically claim it.
5. Create a Blnk balance linked to the configured customer ledger and the identity.
6. Verify that Blnk returns the requested ledger, identity, currency, and a zero opening balance.
7. Persist the Blnk balance ID and only then activate the local wallet.

The unique constraints on user identity and (owner, currency), together with conditional state transitions, prevent concurrent requests from creating duplicate local wallet records.

## Unknown provider outcomes

Identity and balance creation are external side effects without a client-supplied idempotency reference in the Blnk create APIs. A timeout or persistence failure can occur after Blnk has created the resource. Therefore:

- The operation is marked `unknown` and the local wallet remains frozen.
- The API does not automatically retry an ambiguous create request.
- Repeated provisioning returns HTTP 409 until an operator reconciles the Blnk resource using the stable `momken_user_id` metadata and the relevant ledger/currency/identity relationship.
- Recovery must persist the discovered Blnk resource ID and transition state under a controlled operations procedure. Do not delete or recreate a potentially existing Blnk resource to clear an unknown state.

## Credentials

The API provisioning credential is separate from payment processing and must be scoped to `identities:write` and `balances:write`. The payment-processing credential is separately scoped to `transactions:write` and `balances:read`. Never put the Blnk master key in the application API environment.

## Currency and funding

Blnk balances are integer-based. Currency precision is selected for each transaction, not at balance creation. This phase intentionally does not establish YER/SAR/USD precision policy, issue funds, or expose deposit/withdrawal/payment rails. All new balances must be zero. Only synthetic development funding may be added in a later, explicitly controlled phase.

## Phone-only customer activation

A phone-first customer remains in `pending_verification` through OTP and KYC submission.
The independent KYC checker moves the account to `pending_activation`; this status is
not eligible for login. The activation orchestrator then creates the Blnk identity using
the verified E.164 phone number (email omitted), provisions YER, SAR, and USD balances,
and verifies every balance is ready and has a Blnk ID. Only after all three balances and
the identity are ready does a guarded database transition set the customer to `active`.
If any Blnk create result is ambiguous, the account remains `pending_activation` and
the unknown resource must be reconciled manually. No automatic retry or wallet-session
issuance occurs while activation is pending.
