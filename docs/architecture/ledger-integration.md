# Blnk Ledger Integration

## Ownership boundaries

- Blnk is the authoritative double-entry ledger and source of truth for monetary balances and transaction state.
- The wallet application database stores customer, wallet, merchant, agent, authorization, and workflow records. It must not independently calculate or overwrite a monetary balance.
- Store Blnk resource IDs against application-owned wallet records. Treat Blnk IDs and responses as external references, not as authorization credentials.

## Transaction rules

- Send amounts as integer `precise_amount` values with an explicit currency `precision`; never use floating-point amounts for wallet movement.
- Every transaction must carry a stable, unique application reference. Retries must reuse the same reference so Blnk's idempotency protection prevents duplicate postings.
- Wallet transfers must not enable overdrafts. `allow_overdraft` remains false.
- Keep Blnk's queue enabled. A `QUEUED` response means accepted for processing, not completed. The application must wait for a terminal state from a verified webhook or a status lookup before presenting a transfer as completed.
- Do not retry money-moving POST requests automatically. The official Go SDK is configured for one attempt.

## API key separation

- The Go service client is designed to be configured with a scoped API key; do not inject the Blnk master key into the runtime service.
- The runtime payment-service key should have only `transactions:write` and `balances:read` scopes.
- Provisioning ledgers, identities, and balances is an administrative workflow. Use a separate short-lived provisioning credential with only the required write/read scopes, then revoke it. Never put the master key in application runtime configuration.
- Blnk secure mode authenticates the caller using `X-Blnk-Key`; it does not provide transport encryption. Use TLS at the service boundary outside local development.

## Current implementation boundary

The `internal/ledger` package wraps the official `github.com/blnkfinance/blnk-go` SDK (v1.7.1, targeting Blnk Core 0.15.9). It supports creating a queued transaction, looking up a transaction by its stable reference, and reading a balance including queued movements when requested.

The wallet HTTP API now supports authenticated customer provisioning of a Blnk identity and linked zero-balance YER, SAR, and USD balances using a separate scoped provisioning key. See [wallet provisioning](wallet-provisioning.md). Ambiguous Blnk create outcomes are frozen for manual reconciliation; provisioning create calls are not automatically retried.

The wallet HTTP API still does not expose money movement. Before exposing transfer endpoints, complete currency precision policy, durable idempotency and transfer state reconciliation, verified webhook signature handling, and production-grade authentication and operational controls.

## Safety boundary

All development and test transactions must use synthetic funds and isolated development ledgers. Do not connect real payment rails or process customer funds until licensing, regulatory review, provider contracts, reconciliation controls, and operational approvals are documented.
