# Local Development

## Prerequisites

- Docker Engine and Docker Compose v2
- Go 1.25+ for running API tests outside Docker

## Start

1. Copy `.env.example` to `.env`.
2. Replace every example password and secret with unique random development values.
3. Start the services:

```sh
docker compose up -d app-postgres blnk-postgres redis blnk-server blnk-worker
docker compose ps
```

After the application database reports healthy, apply the application database migrations in order using your PostgreSQL migration runner or psql:

```sh
for migration in migrations/0001_wallet_transfers.sql migrations/0002_identity_wallets.sql migrations/0003_auth_sessions.sql migrations/0004_blnk_wallet_provisioning.sql; do
  docker compose exec -T app-postgres sh -c 'exec psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' < "$migration"
done
docker compose up --build -d api
```

Wallet provisioning:
- Provision the customer's three wallets using `POST /v1/wallets/provision` with `Authorization: Bearer <access_token>`.
- List the authenticated customer's wallets using `GET /v1/wallets`.
- Provisioning creates one Blnk individual identity and three linked zero-balance wallets: YER, SAR, and USD. It does not fund wallets.
- Before enabling provisioning, create the shared customer-wallet ledger in Blnk and create a dedicated scoped API key with only `identities:write` and `balances:write`. Do not use the Blnk master key or the payment-processing key.
- Set `BLNK_BASE_URL`, `BLNK_CUSTOMER_LEDGER_ID`, and `BLNK_PROVISIONING_API_KEY` together in `.env`. The API container reaches the Blnk service at `http://blnk-server:5001`; do not use the host loopback URL from inside the container.
- If a create request times out or its result cannot be persisted, the wallet is frozen and marked `unknown`. The API returns HTTP 409 and deliberately does not retry the Blnk create call. Operations must reconcile the stable `momken_user_id` metadata with Blnk before a controlled recovery. This avoids silently creating duplicate identities or balances.
- Currency precision is not set on Blnk balance creation. It must be explicitly configured and validated at transaction time; this phase does not assume a precision or enable money movement.
- This development provisioning flow is not production KYC. Before production, require verified contact details, approved KYC/AML policy, consent and privacy review, and an operations-approved reconciliation procedure.

API:
- Register: `POST /v1/auth/register` with JSON `{"email":"user@example.com","password":"at-least-12-chars"}`
- Login: `POST /v1/auth/login` with the same credential fields
- Current user: `GET /v1/auth/me` with `Authorization: Bearer <access_token>`
- Logout: `POST /v1/auth/logout` with the same bearer header
- Liveness: http://127.0.0.1:8080/health/live
- Readiness: http://127.0.0.1:8080/health/ready

Blnk Core:
- Local endpoint: http://127.0.0.1:5001
- Health check: http://127.0.0.1:5001/health

Run Go tests:

```sh
go test ./...
```

Stop:

```sh
docker compose down
```

To remove development data volumes as well (destructive):

```sh
docker compose down -v
```

## Authentication and wallet ownership

- Passwords use Argon2id; only the encoded password hash is persisted.
- Access tokens are random opaque bearer credentials. Only SHA-256 token fingerprints are stored; tokens expire after 12 hours and can be revoked.
- Public registration creates the `customer` role only. Privileged roles must be provisioned through a controlled operator process.
- Create the first administrator only through the one-time bootstrap command after migrations, while `wallet_users` is empty:

```sh
set -a; . ./.env; set +a
export APP_DATABASE_URL="postgres://${APP_POSTGRES_USER:-wallet}:${APP_POSTGRES_PASSWORD}@127.0.0.1:5433/${APP_POSTGRES_DB:-momken_wallet}?sslmode=disable"
read -rp "Admin email: " AUTH_BOOTSTRAP_EMAIL
read -rsp "Admin password: " AUTH_BOOTSTRAP_PASSWORD; echo
export AUTH_BOOTSTRAP_EMAIL AUTH_BOOTSTRAP_PASSWORD
go run ./cmd/bootstrap-admin
unset AUTH_BOOTSTRAP_PASSWORD
```

The bootstrap command refuses to run once any user exists. Do not expose its password through source files or committed environment files.
- Registration, login, and logout audit events are committed in the same PostgreSQL transaction as their associated user/session change.
- Wallet transfer authorization resolves Blnk balance IDs server-side and requires both active wallets to belong to the authenticated actor and share a currency. No transfer HTTP route is exposed yet.
- Apply migrations before starting the API. The API does not automatically migrate the database.

## Safety

All development transactions must be synthetic. Never use customer funds, production credentials, production provider endpoints, or live payment rails in this environment. Do not expose database or Redis ports publicly. API and Blnk ports bind to loopback by default.


## Synthetic funding (development only)

Synthetic funding is disabled by default. To enable it in an isolated development deployment, set `APP_ENV=development`, `SYNTHETIC_FUNDING_ENABLED=true`, and configure a dedicated `BLNK_SYNTHETIC_FUNDING_API_KEY` scoped only for transaction writes and balance reads. Configure `BLNK_SYNTHETIC_LEDGER_ID` to the same development ledger used by customer wallets and set one dedicated source balance ID for each of YER, SAR and USD. Each source must be a Blnk General Ledger balance with an `@` indicator and metadata `synthetic_source=true`, `environment=development`; it must already hold synthetic test funds. The funding path verifies both source and destination balances against Blnk and always posts with overdraft disabled. Never enable this flag in production.

Apply application migrations in order through `0006_synthetic_funding.sql` before enabling the endpoint. The endpoint is admin-only and requires a currently approved currency policy. Do not create or seed any real-money balance as part of development setup.
