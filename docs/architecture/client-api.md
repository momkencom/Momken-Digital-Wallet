# Customer mobile API

The Flutter customer application uses the versioned /v1 API. All customer resources are scoped to the authenticated bearer-token subject; the client must never submit an owner/user ID as authority.

## Authentication

- POST /v1/auth/register — create a customer account and return a bearer session; optional display_name accepts up to 80 Unicode letters/marks with safe spacing and punctuation.
- PATCH /v1/auth/me — update the authenticated customer display name; the change is audited.
- POST /v1/auth/me/alternate-number — choose one unique 10-digit customer alias. It can be assigned only once and cannot be changed; conflicts return 409.
- GET /v1/auth/me — retrieve the current authenticated account, including display name, immutable Momken account number, optional immutable 10-digit alternate number, and verified phone state.
- POST /v1/auth/login — authenticate with email and password.
- POST /v1/auth/refresh — rotate a single-use refresh token and issue a new access/refresh token pair.
- POST /v1/auth/change-password — verify the current password, set a new password, and revoke every active session; the customer must log in again.
- POST /v1/auth/logout — revoke the current bearer session.
- POST /v1/auth/phone/otp and POST /v1/auth/phone/verify — attach and verify a Yemen mobile number through Momken WhatsApp OTP; both operations require an active customer account.

Access tokens are bearer credentials with a 12-hour lifetime. Refresh tokens are single-use, rotate atomically, and expire after 30 days. Store both only in platform-protected secure storage; never log them or send them to Blnk or the WhatsApp provider. A successful refresh invalidates the previous access token. Reuse of an already-rotated refresh token revokes the active session family and requires a new login. Sessions created before migration 0018 have no refresh token and require a fresh login after the migration. Registration always creates the customer role; role selection is not a client capability.

## Wallets

- GET /v1/wallets — list the authenticated customer's wallet metadata and provisioning state.
- POST /v1/wallets/provision — request idempotent wallet provisioning for supported currencies.
- GET /v1/wallets/balances — return exact posted-balance snapshots for all active, fully provisioned customer wallets in one request.
- GET /v1/wallets/{id}/statement — read the owner's statement page and authoritative current balance snapshot.

The balances response contains a wallets array. Each item contains wallet_id, currency, and balance with precise_amount, precision, and currency. Amounts are exact integer strings in the currency's configured minor-unit precision. Clients must not parse them through binary floating point.

The balance endpoint reads Blnk's posted balance (with_queued=false); queued amounts are not included. It fails the entire request if any listed wallet's authoritative balance cannot be read or does not match its configured currency. It never returns Blnk balance identifiers. When the dedicated BLNK_STATEMENT_READ_API_KEY is configured, statement movements are loaded from Blnk's wallet-filtered transaction feed (APPLIED only), merged from source/destination filters, with exact integer amounts, date-aware bounded pagination, and counterparty labels resolved from Momken wallet records. Otherwise, the API falls back to application posting records and identifies that source explicitly. The direct feed omits Blnk transaction IDs and balance IDs.

Statement movements include APPLIED wallet-filtered Blnk transactions when BLNK_STATEMENT_READ_API_KEY is configured; otherwise they include the supported applied application posting records (transfers, merchant purchases, synthetic funding, and purchase refunds). Both modes include debit/credit direction, safe counterparty display details where available, masked account numbers, and no internal Blnk IDs. The statement balance always comes from Blnk. Balance reads require BLNK_BALANCE_READ_API_KEY with balances:read scope; direct transaction history additionally requires a distinct read-only BLNK_STATEMENT_READ_API_KEY with transaction-filter/read scope. Both keys must be separate from provisioning and transfer credentials. Apply migration 0034 for bounded fallback-history indexes, migration 0035 for purchase refunds, and migration 0018 before deploying refresh-token support.

## Transfers

- POST /v1/transfers — create a customer-to-customer transfer. Requires Idempotency-Key.
- GET /v1/transfers — list incoming and outgoing transfers involving the authenticated customer's wallets with opaque cursor pagination.
- GET /v1/transfers/{id} — read one incoming or outgoing transfer involving the authenticated customer's wallets.
- POST /v1/recipients/lookup — resolve an eligible recipient before confirmation; returns only display name, masked account number, and currency.

History responses include direction and counterparty display name; the counterparty account number is masked to its last four digits. Migration 0020 adds source/destination history indexes for bounded pagination. Recipient lookup excludes the caller and requires an active customer and ready wallet (plus verified phone for mobile lookup). A 10-digit identifier resolves only against the immutable alternate number; the 12-digit Momken account number remains separate. Customer-level lookup limits are 10 per minute and 100 per day. Migration 0021 stores only lookup timestamps for rate limiting; submitted identifiers are not retained. A customer can read a transfer only when they own its source or destination wallet. Ledger identifiers and internal references are never returned.

See wallet-transfers.md for exact amount, currency-policy, idempotency, recipient-resolution, and ambiguous-outcome rules.


## Merchant purchase refunds

- `POST /v1/merchant/purchases/{id}/refund`
- Requires an active, phone-verified merchant session and an `Idempotency-Key`.
- The merchant supplies its own source wallet, currency, and a positive exact integer amount in minor units. The destination is not client-controlled: it is resolved from the original applied purchase and credits only the customer wallet that funded that purchase.
- Partial refunds are supported. The sum of initiating, pending, applied, and unknown refunds is reserved atomically against the original purchase amount; rejected refunds release their reservation. A duplicate key replays the same operation, while changed input conflicts.
- Refunds use the original purchase currency precision and policy version. A precision mismatch fails closed. The original purchase record is immutable.
- An ambiguous Blnk result returns HTTP 202 and must be resolved through the admin purchase-refund reconciliation endpoint before a new refund is attempted.
- The API never returns Blnk transaction IDs or balance IDs. Applied refunds appear as customer statement credits and merchant statement debits.

## Important production boundary

These routes provide the customer app's current identity, wallet, transfer, and statement foundations. They do not by themselves establish production authorization for real-money deposits, withdrawals, card payments, remittances, or cash-out. Those require approved providers, compliance controls, operational reconciliation, and explicit release authorization. Blnk remains authoritative for balances; the application database is not a balance ledger.

Customer profile display names are presentation data, not identity proof. The customer cannot change email, role, status, account number, or phone verification through this endpoint. Apply migration 0019 before deploying profile support and migration 0022 before enabling alternate-number assignment and lookup.

Alternate-number assignment is limited to 5 attempts per hour per client IP. Sensitive write/authentication endpoints are also rate-limited per client IP at the API layer using Redis:

| Endpoint | Limit |
|---|---:|
| Login | 10/minute |
| Registration | 5/hour |
| Refresh | 30/minute |
| Password change | 5/hour |
| Phone OTP request | 3/minute |
| Phone OTP verification | 10/5 minutes |
| Recipient lookup | 30/minute per IP, plus 10/minute and 100/day per customer |
| Transfer creation | 10/minute |
| Wallet provisioning | 3/hour |

Exceeded limits return HTTP 429 with Retry-After. If Redis protection is unavailable, these sensitive requests fail closed with HTTP 503. Client IP is taken from the trusted local reverse proxy header only when the Go API connection itself is loopback.
