# Customer API production-readiness gates

This checklist describes the release gates for the Flutter customer API. Passing Go tests and running the development API does not authorize real-money production traffic.

## Development environment configuration audit

The development API service was inspected without printing secret values:

| Setting | Development status | Required capability |
|---|---|---|
| `BLNK_BASE_URL` | Configured | Blnk API host |
| `BLNK_CUSTOMER_LEDGER_ID` | Missing | Customer ledger provisioning |
| `BLNK_PROVISIONING_API_KEY` | Missing | Customer identity and wallet creation |
| `BLNK_TRANSFER_API_KEY` | Missing | Internal transfer hold/commit and reconciliation |
| `BLNK_BALANCE_READ_API_KEY` | Missing | Posted balance reads |
| `BLNK_STATEMENT_READ_API_KEY` | Missing | Wallet-filtered APPLIED transaction history |
| `WA_MOMKEN_BASE_URL` | Configured | WhatsApp OTP host |
| `WA_MOMKEN_API_KEY` | Missing | Phone verification delivery |
| `PHONE_OTP_HASH_SECRET` | Missing | OTP HMAC protection |

Do not reuse the provisioning, transfer, balance-read, or synthetic-funding credentials. Each Blnk key must have only its required scope. Keep all secrets in the service environment; never commit them.

## Required before production

- [ ] Provision a dedicated Blnk customer ledger and scoped provisioning key.
- [ ] Provision a dedicated Blnk transfer key with only required create/read/inflight-update scopes.
- [ ] Provision a separate read-only Blnk key for posted balances and statements.
- [ ] Configure WhatsApp OTP credentials and a random secret of at least 32 bytes.
- [ ] Approve currency policies and limits for YER, SAR, and USD.
- [ ] Configure dedicated KYC encryption and identity-HMAC secrets (32+ random bytes each), provision and validate a private evidence vault, complete retention/key-rotation controls, and test KYC end-to-end. Migrations 0040 (KYC) and 0041 (merchant settlement reconciliation evidence) are applied in development only.
- [ ] Complete AML, sanctions screening, fraud monitoring, complaints, and operational escalation procedures.
- [ ] Complete real-ledger reconciliation and incident/rollback rehearsals before enabling real transfers.
- [ ] Ensure the Flutter client persists refresh tokens in platform secure storage, rotates them on 401/expiry, handles refresh-token reuse revocation, and clears both tokens on logout. The current Flutter client stores only the access token and does not yet implement refresh-token rotation.
- [ ] Ensure the client completes phone verification where required and presents the recipient confirmation details before transfer submission.
- [ ] Complete device/platform security review, privacy review, load testing, and production monitoring/alerting.
- [ ] Review and apply all required migrations through 0041 to the production database in the approved maintenance/release window; migration 0034 adds bounded statement-history indexes, 0035 adds merchant purchase refunds, 0036 adds governed merchant fee policies and purchase fee allocations, 0037 adds fee-aware refund allocations, 0038 adds maker-checker merchant settlement batches, and 0039 adds versioned transaction-limit policies and velocity reservations, and 0040 adds encrypted KYC cases, maker-checker reviews, and KYC permissions, while 0041 adds append-only merchant settlement reconciliation runs and item findings. Verify backups, migration order, and rollback/recovery procedures.
- [ ] Confirm purchase-refund, fee-allocation, settlement-batch, settlement-reconciliation, transaction-limit, and KYC immutability triggers exist; API startup fails closed if migrations 0035–0041 are incomplete. Confirm platform fee balances and approved fee policies before enabling non-zero fees. Independently approve transaction-limit policies for every enabled currency/role/operation combination before opening traffic; no approved policy intentionally blocks that operation.

## Verified in development

- Go unit/integration tests, full race suite, `go vet`, and API build passed.
- Migrations 0019–0021 are present in the development PostgreSQL schema.
- API listens only on `127.0.0.1:18080`; Nginx routes `/v1/*` on `dev.wallet.momken.com` to the Go API.
- Public TLS API routing returns the expected unauthenticated responses; the Next.js root remains available.
- Redis-backed API limits return 429 when exceeded and fail closed if the counter is unavailable.
- No production deployment or production configuration change was performed.

Real-money operations remain disabled until every applicable gate above is completed and explicitly approved.
