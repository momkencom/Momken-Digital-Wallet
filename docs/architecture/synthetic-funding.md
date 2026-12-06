# Development synthetic funding

Synthetic funding is a development-only operator facility. It is disabled by default and the API route is not registered unless `SYNTHETIC_FUNDING_ENABLED=true` and `APP_ENV=development`.

- The funding API requires an authenticated `admin` role and a separate Blnk API key scoped to transaction creation and balance reads. It never uses the provisioning key or a Blnk master key.
- Three dedicated Blnk General Ledger source balances must be configured, one per currency. Each must have an `@` indicator, `meta_data.synthetic_source=true`, and `meta_data.environment=development`.
- Every source balance and destination wallet balance is fetched from Blnk before posting and must belong to the configured development ledger and requested currency. The destination wallet must be active and fully provisioned.
- The source account must already contain synthetic funds. Transactions use `AllowOverdraft=false`; the application never mints funds by overdrawing the source. Blnk remains the source of truth and rejects insufficient funds.
- The approved currency policy supplies precision and amount bounds. With no approved policy, funding is rejected.
- Every operation has an idempotency key, durable reference, status, and security-audit entries. Ambiguous outcomes are marked `unknown`; operators must reconcile by reference and callers retry only with the same key.
- Blnk transaction metadata includes `synthetic=true`, `environment=development`, the initiating admin ID, and policy version.

## Configuration

Set `APP_ENV=development`, `SYNTHETIC_FUNDING_ENABLED=true`, `BLNK_SYNTHETIC_FUNDING_API_KEY`, `BLNK_SYNTHETIC_LEDGER_ID`, and `BLNK_SYNTHETIC_SOURCE_YER`, `..._SAR`, `..._USD`. The synthetic ledger ID must equal the configured development customer ledger ID. Production and test environments reject the enabled flag. Keep the flag false until the dedicated source balances have been provisioned and pre-funded with synthetic test value.

The endpoint is `POST /v1/admin/synthetic-fundings`; it requires `Authorization: Bearer ...` and `Idempotency-Key`. Body fields are `wallet_id`, `currency`, and integer-string `amount`. It is not a payment rail, cash-out facility, or production funding path.

No live Blnk balances were created or funded, no environment secrets were written, and no migrations were applied to a live database during this implementation.
