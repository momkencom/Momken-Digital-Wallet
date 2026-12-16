# Local Development

## Prerequisites

- Docker Engine and Docker Compose v2 (PostgreSQL, Redis and Blnk dependencies only)
- Go 1.25+ (the API runs natively on the host; it is not a development container)

## Start

1. Copy `.env.example` to `.env`.
2. Replace every example password and secret with unique random development values.
3. Start only the allowed development containers:

```sh
docker compose up -d app-postgres blnk-postgres redis blnk-server blnk-worker
docker compose ps
```

4. After PostgreSQL reports healthy, apply every SQL migration in lexical order:

```sh
for migration in migrations/*.sql; do
  docker compose exec -T app-postgres sh -c 'exec psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' < "$migration"
done
```

5. Build and run the API natively (no API Docker container in development):

```sh
go build -trimpath -o bin/wallet-api ./cmd/api
mkdir -p "$HOME/.config"
set -a; . ./.env; set +a
python3 - <<'PYCONFIG'
from pathlib import Path
from urllib.parse import quote
import os
url = 'postgres://{}:{}@127.0.0.1:15433/{}?sslmode=disable'.format(
    quote(os.environ.get('APP_POSTGRES_USER', 'wallet'), safe=''),
    quote(os.environ['APP_POSTGRES_PASSWORD'], safe=''),
    quote(os.environ.get('APP_POSTGRES_DB', 'momken_wallet'), safe=''),
)
p = Path.home() / '.config/momken-digital-wallet-api.env'
p.write_text('APP_DATABASE_URL=' + url + '\n')
p.chmod(0o600)
PYCONFIG
sudo install -m 0644 deploy/systemd/momken-digital-wallet-api.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now momken-digital-wallet-api.service
sudo systemctl status momken-digital-wallet-api.service --no-pager
```

Wallet provisioning:
- Provision the customer's three wallets using `POST /v1/wallets/provision` with `Authorization: Bearer <access_token>`.
- List the authenticated customer's wallets using `GET /v1/wallets`.
- Provisioning creates one Blnk individual identity and three linked zero-balance wallets: YER, SAR, and USD. It does not fund wallets.
- Before enabling provisioning, create the shared customer-wallet ledger in Blnk and create a dedicated scoped API key with only `identities:write` and `balances:write`. Do not use the Blnk master key or the payment-processing key.
- Set `BLNK_BASE_URL`, `BLNK_CUSTOMER_LEDGER_ID`, and `BLNK_PROVISIONING_API_KEY` together in `.env`. The native development API reaches Blnk at `http://127.0.0.1:5001`. Production API containers use the Compose service hostname `http://blnk-server:5001`.
- If a create request times out or its result cannot be persisted, the wallet is frozen and marked `unknown`. The API returns HTTP 409 and deliberately does not retry the Blnk create call. Operations must reconcile the stable `momken_user_id` metadata with Blnk before a controlled recovery. This avoids silently creating duplicate identities or balances.
- Currency precision is not set on Blnk balance creation. It must be explicitly configured and validated at transaction time; this phase does not assume a precision or enable money movement.
- This development provisioning flow is not production KYC. Before production, require verified contact details, approved KYC/AML policy, consent and privacy review, and an operations-approved reconciliation procedure.

API:
- Interactive Swagger UI: https://dev.wallet.momken.com/docs/ (OpenAPI 3.1: https://dev.wallet.momken.com/openapi.yaml).
- Alternate number: `POST /v1/auth/me/alternate-number` with bearer auth and JSON `{"alternate_number":"1234567890"}`. It is globally unique, exactly 10 digits, and can be selected once only.
- Register: `POST /v1/auth/register` with JSON `{"phone":"777454765","password":"at-least-12-chars","display_name":"Customer Name"}`; Yemen mobile number is the only supported identifier and display_name is optional. Registration creates a restricted session until phone verification.
- Update profile: `PATCH /v1/auth/me` with `Authorization: Bearer <access_token>` and JSON `{"display_name":"Customer Name"}`.
- Login: `POST /v1/auth/login` with `{"phone":"777454765","password":"..."}`. Active accounts require phone OTP before a full session is issued; pending accounts can recover a restricted phone-enrollment session.
- Current user: `GET /v1/auth/me` with `Authorization: Bearer <access_token>`
- Refresh: `POST /v1/auth/refresh` with JSON `{"refresh_token":"<refresh_token>"}`; refresh tokens rotate once and the previous access token is revoked.
- Change password: `POST /v1/auth/change-password` with the current bearer token and JSON `{"current_password":"...","new_password":"..."}`; all sessions are revoked and the customer must log in again.
- Recipient confirmation: `POST /v1/recipients/lookup` with bearer auth and JSON `{"identifier":"712345678","currency":"YER"}`; lookup is rate-limited to 10/minute and 100/day per customer.
- Logout: `POST /v1/auth/logout` with the same bearer header
- Liveness: http://127.0.0.1:18080/health/live
- Readiness: http://127.0.0.1:18080/health/ready

Blnk Core:
- Local endpoint: http://127.0.0.1:5001
- Health check: http://127.0.0.1:5001/health

Run Go tests:

```sh
go test ./...
```

Stop development services:

```sh
sudo systemctl stop momken-digital-wallet-api.service
docker compose stop app-postgres blnk-postgres redis blnk-server blnk-worker
```

The API is a native `systemd` process in development. Nginx routes `https://dev.wallet.momken.com/v1/*` directly to `127.0.0.1:18080`; all other paths continue to the Next.js admin app on port 3002. Keep the versioned API location ahead of the catch-all frontend location. Docker Compose retains an API service for production deployment only. PostgreSQL, Redis and Blnk are the only development containers. Redis is published on loopback at `127.0.0.1:16379`; it is not exposed publicly. Redis-backed API rate limiting protects login, registration, refresh, password changes, OTP, recipient lookup, transfer creation, and wallet provisioning.

To remove development data volumes as well (destructive):

```sh
docker compose down -v
```

## Authentication and wallet ownership

- Passwords use Argon2id; only the encoded password hash is persisted.
- Access tokens are random opaque bearer credentials (not JWTs). Only SHA-256 token fingerprints are stored; access tokens expire after 15 minutes. Refresh tokens are also random, stored only as SHA-256 fingerprints, rotate atomically on use, and expire after 30 days. Reuse detection revokes the affected session family. Migration 0018 adds refresh-token and family storage. Existing sessions created before that migration must log in again to obtain a refresh token. Password changes revoke every active session.
- Public registration creates the `customer` role only. Privileged roles must be provisioned through a controlled operator process.
- Create the first administrator only through the one-time bootstrap command after migrations, while `wallet_users` is empty:

```sh
set -a; . ./.env; set +a
export APP_DATABASE_URL="postgres://${APP_POSTGRES_USER:-wallet}:${APP_POSTGRES_PASSWORD}@127.0.0.1:15433/${APP_POSTGRES_DB:-momken_wallet}?sslmode=disable"
read -rp "Admin email: " AUTH_BOOTSTRAP_EMAIL
read -rsp "Admin password: " AUTH_BOOTSTRAP_PASSWORD; echo
export AUTH_BOOTSTRAP_EMAIL AUTH_BOOTSTRAP_PASSWORD
go run ./cmd/bootstrap-admin
unset AUTH_BOOTSTRAP_PASSWORD
```

The bootstrap command refuses to run once any user exists. Do not expose its password through source files or committed environment files.
- Registration, login, and logout audit events are committed in the same PostgreSQL transaction as their associated user/session change.
- Wallet transfer authorization resolves Blnk balance IDs server-side. The sender must own the source wallet; the recipient may be another active customer with a ready wallet in the same currency. The transfer route is disabled unless a dedicated `BLNK_TRANSFER_API_KEY` is configured. Customer wallet balances require a read-only `BLNK_BALANCE_READ_API_KEY` scoped to balance reads only. Direct Blnk statement transaction history additionally requires a distinct read-only `BLNK_STATEMENT_READ_API_KEY` scoped to transaction filtering; without it, statement movements use explicitly labelled application posting records.
- Apply all required migrations in lexical order (0001–0041) before starting the API; migration 0034 adds bounded statement-history indexes, 0035 adds purchase refunds, 0036 adds governed merchant fee policies and purchase fee allocations, 0037 adds fee-aware refund allocations, 0038 adds maker-checker merchant settlement batches, and 0039 adds versioned transaction-limit policies and durable velocity reservations, migration 0040 adds KYC cases and maker-checker reviews, and migration 0041 adds append-only settlement reconciliation evidence. The API does not automatically migrate the database and fails closed if required refund, fee, settlement, or transaction-limit schema objects are missing. Before enabling wallet transfers, merchant purchases, or refunds, create and independently approve a policy for each currency, actor role, and operation type; no approved policy means the operation is blocked. Registration returns the server-assigned 12-digit Momken account number; it is also returned by login and `/v1/auth/me`.

## Internal transfers and recipient lookup

- `POST /v1/transfers` requires a bearer session and `Idempotency-Key`. The `destination` field accepts a Yemen 9-digit mobile number, a 12-digit Momken account number, or an explicit `wlt_...` wallet ID.
- Amount is a positive integer string in precise minor units; approved currency policy supplies precision and limits. The caller never supplies Blnk balance IDs or precision.
- Mobile input is normalized to `+9677XXXXXXXX`. Lookup is permitted only after the user completes the Momken WhatsApp OTP flow and `phone_verified_at` is populated; unverified mobile values fail closed.
- Blnk inflight transactions reserve the sender's funds before the synchronous commit. If the outcome is uncertain, Momken stores `unknown`, returns the durable transfer ID, and does not create a second transaction. Operations must reconcile against Blnk.
- Configure a dedicated Blnk transaction API key in `BLNK_TRANSFER_API_KEY`; do not reuse provisioning or synthetic-funding credentials. No key is configured in the example environment by default.

## KYC / customer due diligence (development)

- Migration `0040_kyc_customer_due_diligence.sql` adds privacy-minimized KYC case storage, immutable review history, and explicit admin permissions. Apply migrations through `0041` in lexical order before starting the current API.
- KYC submissions remain disabled unless both `KYC_DATA_ENCRYPTION_KEY` and `KYC_IDENTITY_HMAC_SECRET` are configured with independent random values of at least 32 characters. Keep them in the service secret file with mode `0600`; never commit them or reuse Blnk/OTP credentials.
- The API stores encrypted profile fields and an HMAC document fingerprint only. It does not store document images or raw document numbers. Reviewers must provide an opaque `vault-...` evidence reference and SHA-256 digest from a separately secured evidence vault. Do not enable live identity intake until that vault, access policy, retention, and key-rotation procedures are validated.
- Merchant activation now requires an unexpired `verified` KYC case. This does not gate customer wallet transfers or purchases.

## Safety

All development transactions must be synthetic. Never use customer funds, production credentials, production provider endpoints, or live payment rails in this environment. Do not expose database or Redis ports publicly. API and Blnk ports bind to loopback by default.


## Synthetic funding (development only)

Synthetic funding is disabled by default. To enable it in an isolated development deployment, set `APP_ENV=development`, `SYNTHETIC_FUNDING_ENABLED=true`, and configure a dedicated `BLNK_SYNTHETIC_FUNDING_API_KEY` scoped only for transaction writes and balance reads. Configure `BLNK_SYNTHETIC_LEDGER_ID` to the same development ledger used by customer wallets and set one dedicated source balance ID for each of YER, SAR and USD. Each source must be a Blnk General Ledger balance with an `@` indicator and metadata `synthetic_source=true`, `environment=development`; it must already hold synthetic test funds. The funding path verifies both source and destination balances against Blnk and always posts with overdraft disabled. Never enable this flag in production.

Apply application migrations in order through `0006_synthetic_funding.sql` before enabling the endpoint. The endpoint is admin-only and requires a currently approved currency policy. Do not create or seed any real-money balance as part of development setup.


## Phone verification via Momken WhatsApp

- Configure `WA_MOMKEN_BASE_URL=https://wa.momken.com`, a tenant business API key in `WA_MOMKEN_API_KEY` with `messages:send`, and a separate random `PHONE_OTP_HASH_SECRET` (32+ characters).
- Do not use the Momken WhatsApp admin key or ChatGPT connector credentials in the wallet backend. Generate a tenant business API key in the Momken WhatsApp control plane and keep it in the dev secret store.
- `POST /v1/auth/phone/otp` and `POST /v1/auth/phone/verify` require the wallet user's bearer session. Codes expire after five minutes, allow five attempts, and are rate-limited per user and phone.
- The adapter calls `POST https://wa.momken.com/v1/messages` with `channel=device_pairing`. HTTP 202 means accepted by the gateway, not delivered. A disconnected tenant device causes OTP delivery to fail closed.
- Apply migrations 0008 and 0009 before enabling the flow. Never log or return OTP values.

## Authentication API audit

- OpenAPI defaults to opaque bearer-session authentication. Public exceptions are registration, password login, refresh, password recovery, OTP login challenge completion, the retired passwordless OTP route, public payment-link resolution, health probes, and staff invitation acceptance using its own single-use invitation token.
- Protected profile and password operations validate the bearer session before parsing request bodies. Pending phone registrations can re-authenticate with their password only to obtain a restricted phone-enrollment session; wallet APIs remain unavailable until phone verification succeeds.
- Run `python3 scripts/audit_api_auth.py --base-url https://dev.wallet.momken.com` to test every OpenAPI operation with missing and invalid bearer credentials. The audit sends empty request bodies only; it does not register accounts, send OTPs, execute transactions, or mutate resources. A 429 is reported as rate-limited/inconclusive rather than an authentication pass. It requires PyYAML (`python3 -m pip install PyYAML`).


## Merchant settlement ledger reconciliation (development)

- Migration `0041_merchant_settlement_reconciliation.sql` adds append-only reconciliation runs and per-source findings, plus the explicit `admin.merchant_settlements.reconcile` permission. API startup fails closed unless migration `0041` and its immutability triggers are present.
- `POST /v1/admin/merchant-settlements/{id}/reconcile` is available only for an independently approved batch. It reads Blnk transactions by stable source reference and verifies applied status, exact minor-unit amount, currency, precision, source/destination balances, and fee distributions. It stores one immutable result per allocated purchase/refund source.
- `GET /v1/admin/merchant-settlements/{id}/reconciliations` and `GET /v1/admin/merchant-settlements/{id}/reconciliations/{runID}` expose run history and item-level evidence. Reruns append new evidence; they never overwrite earlier findings.
- Results are `matched`, `exception`, or `unknown`; missing transactions, mismatched legs, and provider timeouts remain visible. Reconciliation is read-only and does not create a Blnk transaction, move money, or mark an external payout as paid.
- Merchant purchase proceeds are already credited to the merchant's internal Blnk wallet. Do not credit the same net amount again during settlement. External payout remains out of scope until a verified beneficiary account and an approved payout rail are implemented separately.


## Protected development testing API

The API can expose non-secret request fixtures to help exercise registration and phone-verification flows. Enable it only in an isolated development environment:

- Set `APP_ENV=development`.
- Set `PHONE_OTP_DEMO_ENABLED=true` and configure the normal demo OTP settings described below.
- Set `TESTING_API_ENABLED=true`.
- Set `TESTING_API_TOKEN` to an independent random secret of at least 32 characters. Do not reuse the OTP hash secret, provider key, or any production credential.

Request `GET /v1/testing/demo` with header `X-Testing-Token: <TESTING_API_TOKEN>`. The response contains example registration, login, and phone-verification request shapes. Example phone numbers are fixtures only; they are not pre-created accounts. The endpoint never returns OTP values, passwords, access tokens, or refresh tokens. It is not registered unless all development-mode configuration checks pass, and responses use `Cache-Control: no-store`.

Do not enable this API in production. To disable it, set `TESTING_API_ENABLED=false` and remove `TESTING_API_TOKEN`, then rebuild and redeploy.

## Local demo OTP and demo customer accounts

Demo OTP is an explicit local-development-only mode. It does not call WhatsApp, and it must never be enabled outside an isolated development deployment.

1. Set `APP_ENV=development`, `PHONE_OTP_DEMO_ENABLED=true`, `PHONE_OTP_DEMO_CODE` to a six-digit test code, and retain an independent `PHONE_OTP_HASH_SECRET` of at least 32 characters.
2. Keep `WA_MOMKEN_API_KEY` out of the demo OTP path. When demo mode is enabled, login, phone enrollment, and password-recovery challenges use the configured demo code and remain subject to the normal challenge expiry, attempt limits, database state, and rate limits.
3. Rebuild and deploy the API image. The image includes a one-shot `/seed-demo` utility.
4. Run the seeder once in the API container:

```sh
C=$(docker ps --format '{{.Names}}' | grep '^api-' | head -1)
docker exec -e APP_ENV=development -e DEMO_SEED_ENABLED=true -e DEMO_PHONE_PREFIX=77700000 "$C" /seed-demo
```

The seeder creates three active, phone-verified customer identities for `+967777000001` through `+967777000003`. It refuses to overwrite any existing phone number, generates unique random passwords, stores only Argon2id password hashes, and prints the credentials once. Save the output securely. If the phone prefix is already in use, rerun with a different unused eight-digit prefix beginning with `7`. Do not use real customer phone numbers.

These are customer-only test identities. The seeder does not create admin/staff privileges, wallets, balances, ledger identities, synthetic funds, or transactions. Wallet provisioning and synthetic funding remain separate, governed operations. The demo code is fixed only to make the isolated development login flow testable; do not publish it or enable this mode in production.

To return to real WhatsApp verification, set `PHONE_OTP_DEMO_ENABLED=false`, remove `PHONE_OTP_DEMO_CODE`, configure a tenant business API key with `messages:send`, and redeploy. The application then uses the WhatsApp adapter and fails closed if the provider rejects the key.
