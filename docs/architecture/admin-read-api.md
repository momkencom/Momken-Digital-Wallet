# Administrator read-only wallet and transfer indexes

The admin console uses dedicated administrator endpoints rather than customer-owned resource APIs.

## Wallet index

- `GET /v1/admin/wallets?limit=50`
- Requires an active authenticated user with role `admin`.
- `limit` is optional and bounded to 1–100 (default 50).
- Returns wallet ID, owner user ID, currency, status, provisioning state, and timestamps.
- Does not return Blnk balance IDs, balances, credentials, or customer contact details.

## Transfer index

- `GET /v1/admin/transfers?limit=50`
- Requires an active authenticated user with role `admin`.
- `limit` is optional and bounded to 1–100 (default 50).
- Returns transfer ID, actor ID, reference, source/destination wallet IDs, amount in integer minor units, currency precision, currency, description, status, and creation time.
- Does not expose idempotency keys, request fingerprints, Blnk transaction IDs, or balance IDs.

Both endpoints are GET-only and read directly from the application PostgreSQL database. They do not contact the ledger provider, initiate transfers, reconcile transactions, or mutate financial state. Customer-facing `GET /v1/wallets` and `GET /v1/transfers` remain owner-scoped and unchanged.

## Wallet statement

- `GET /v1/admin/wallets/{wallet_id}/statement`
- Requires an active administrator session.
- Reads the selected wallet without impersonating its owner; the customer statement route remains owner-scoped.
- Returns the authoritative current balance from Blnk plus applied wallet-filtered transactions when the dedicated statement-read key is configured; otherwise it uses application posting records for transfers, merchant purchases, synthetic funding, and merchant purchase refunds. The direct Blnk feed resolves counterparty labels from wallet metadata and omits internal Blnk IDs.
- Returns HTTP 503 when the ledger integration is not configured; it does not fall back to an application-only balance.
- The internal Blnk balance identifier is never included in the response.

## Audit timeline

- `GET /v1/admin/audit-events?limit=50`
- Requires an active authenticated user with role `admin`.
- `limit` is optional and bounded to 1–100 (default 50).
- Returns the event ID, actor user ID and email (when the actor still exists), action, target type and ID, correlation ID, and occurrence timestamp.
- Reads `wallet_security_audit` with a left join to `wallet_users`, ordered newest-first by timestamp and event ID.
- Does not expose credentials, request payloads, password hashes, or other private metadata. The endpoint is read-only.
