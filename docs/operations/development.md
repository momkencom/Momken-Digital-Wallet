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

API:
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

## Safety

All development transactions must be synthetic. Never use customer funds, production credentials, production provider endpoints, or live payment rails in this environment. Do not expose database or Redis ports publicly. API and Blnk ports bind to loopback by default.
