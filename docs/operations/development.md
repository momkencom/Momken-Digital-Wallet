# Local Development

## Prerequisites

- Docker Engine and Docker Compose v2
- Go 1.25+ for running API tests outside Docker

## Start

1. Copy `.env.example` to `.env`.
2. Replace every example password and secret with unique random development values.
3. Start the services:

```sh
docker compose up --build -d
docker compose ps
```

Before starting the API, apply the application database migrations in order using your PostgreSQL migration runner or psql:

```sh
for migration in migrations/0001_wallet_transfers.sql migrations/0002_identity_wallets.sql migrations/0003_auth_sessions.sql; do
  docker compose exec -T app-postgres sh -c 'exec psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' < "$migration"
done
```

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
