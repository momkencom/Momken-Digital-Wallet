# Ledger reconciliation matching engine (Phase 13A)

This phase adds a deterministic, read-only matching core in `internal/reconciliation`.
It compares normalized application posting records with normalized Blnk transaction
records by reference and reports missing records, duplicate references, and field
mismatches (integer amount, precision, currency, source, destination, and status).

## Current extract coverage update (2026-12-10)

The current implementation reads every transaction returned by the bounded Blnk pagination scan; it no longer filters the ledger side to `wallet_` and `synthetic_` reference prefixes. The application-side extract includes `wallet_transfers`, `wallet_synthetic_fundings`, `wallet_purchases` (including gross amount, exact merchant net, fee amount, and fee balance), and `wallet_purchase_refunds`. For fee-bearing purchases, the Blnk extract preserves each destination distribution and matching verifies the merchant net and platform fee legs independently; it does not infer a split from a single destination field. Blnk `_commit` child records are normalized to their original operation reference and supersede matching inflight parent records in the ledger extract. Blnk transactions from other posting classes are retained and can surface as `missing_application_record` findings rather than being silently discarded. This is a diagnostic signal only: other application posting sources are not yet normalized into the application extract, so the preview and persisted runs remain explicitly incomplete and must not be used for financial close. The application extract remains bounded to the newest 5,000 rows, and the Blnk extract remains bounded to 100 rows per page and 50 pages.

## Safety and completeness requirements

- Matching does not create, commit, void, refund, reverse, or otherwise mutate ledger
  transactions or balances.
- Amounts are compared as base-10 integers; floating-point conversion is never used.
- Duplicate references are treated as ambiguous and are not arbitrarily paired.
- A run is only complete when both extracts cover the same ledger, time window, and
  posting classes. A partial extract must not be described as a full-ledger reconciliation.
- The engine itself does not fetch data, persist findings, approve adjustments, or
  calculate balance proofs. Those require a separately authorized integration phase.
- Until transfers, synthetic funding, fees, reversals, adjustments, and all other
  posting sources are included in the extracts, results are not suitable for financial
  close, settlement certification, or regulatory reporting.

## Finding codes

`invalid_reference`, `missing_ledger_transaction`, `missing_application_record`,
`duplicate_ledger_reference`, `duplicate_application_reference`, `amount_mismatch`,
`precision_mismatch`, `currency_mismatch`, `source_mismatch`,
`destination_mismatch`, and `status_mismatch`.

## Next integration gate

Before enabling an admin endpoint or daily job, implement bounded/paginated extracts
for each posting source and the corresponding Blnk ledger(s), verify the SDK's response
semantics against the deployed Blnk Core version, persist immutable run metadata and
findings, and add maker-checker approval for any proposed corrective action. Findings
must remain read-only until a separate, explicitly approved posting workflow exists.

## Phase 13B: read-only preview integration

`GET /v1/admin/reconciliation/preview` (administrator bearer token) now reads up to
5,000 internal wallet-transfer rows and a bounded Blnk transaction extract (100 rows
per page, at most 50 pages), then returns matching findings. The Blnk client uses the
SDK's documented `GET /transactions` pagination method. It never writes to Blnk or
updates application rows. If Blnk reaches the page cap, the response explicitly says
the extract is partial. Even with a complete Blnk extract, `complete` remains false:
the application side currently covers only internal wallet transfers, not synthetic
funding, fees, reversals, external payments, or other ledger posting classes. This
endpoint is an operational preview only and must not be used for financial close.

The preview currently samples the newest 5,000 application transfer records and at
most 300 Blnk transactions, then limits Blnk matching to `wallet_` references so
unrelated ledger transaction classes do not become false missing-application alerts.
When the Blnk page cap is reached, it suppresses `missing_ledger_transaction`
conclusions because the extract may not contain the matching older ledger row. The
preview remains explicitly incomplete in every case; a production-grade full-history
run needs a persisted cursor/window and a coordinated timestamp boundary.


## Phase 13C: expanded operational preview

The application extract now unions `wallet_transfers` and
`wallet_synthetic_fundings`; the Blnk extract includes `wallet_` and `synthetic_`
references. Both sides retain exact integer amounts, currency, precision, source,
destination, and status. The admin preview supports JSON and a privacy-minimized CSV
(`?format=csv`) containing only reference and finding code. The CSV intentionally
omits wallet IDs, customer identifiers, balances, and internal Blnk transaction IDs.

The preview remains explicitly incomplete. The bounded Blnk transaction scan is not
a coordinated historical window, and other postings (fees, reversals, external
payments, adjustments) are not yet covered. On a partial Blnk scan, missing-on-either-
side findings are suppressed. No per-currency balance certification, persistent run
history, scheduled daily job, maker-checker approval, or corrective posting is enabled
in this phase; those require complete source coverage, an approved schema migration,
and a separate operational approval.

## Phase 13D: persisted run history

Administrators can persist a read-only preview as an immutable reconciliation run:

- `POST /v1/admin/reconciliation/runs` creates a run and its findings atomically.
- `GET /v1/admin/reconciliation/runs` returns the latest 50 runs with findings.
- Each run records the initiating administrator, UTC creation time, source counts,
  scope, completeness note, and finding references/codes.
- The run creation is also recorded in `wallet_security_audit` in the same database
  transaction. Database triggers reject updates and deletes to run and finding rows.
- Migration `0010_reconciliation_runs.sql` must be reviewed and applied through the
  approved deployment/migration process before these endpoints can persist or list
  runs. It has deliberately not been applied by this implementation phase.

Runs remain incomplete by design. The current extraction is bounded and covers only
wallet transfers and synthetic funding. This history is not a financial close, a
currency balance certification, or authorization to correct ledger records. No
scheduler, automated correction, maker-checker approval, or ledger mutation is added.

## Daily reports and run comparisons (Phase 13E)

- `GET /v1/admin/reconciliation/reports/daily?date=YYYY-MM-DD` aggregates persisted findings from the retained run-history window by currency, finding code, and application status. Add `&format=csv` for a CSV export; the default response is JSON.
- `GET /v1/admin/reconciliation/reports/compare?from_run_id=<id>&to_run_id=<id>` compares finding keys between two retained snapshots and reports added, resolved, and unchanged findings.
- Both endpoints require an administrator bearer token and are read-only. They do not trigger a reconciliation run, schedule jobs, or mutate the ledger.
- The daily report currently aggregates at most the latest 100 retained runs returned by the history API. An empty day is marked incomplete; any partial run also makes the daily report incomplete. Currency/status dimensions are stored by migration `0011_reconciliation_finding_dimensions.sql`; apply migrations 0010 and 0011 before using persisted report endpoints on a deployed database.
- Scope remains `wallet_transfers_and_synthetic_funding`; these reports are operational diagnostics, not a complete ledger reconciliation, settlement report, or financial-close certificate. Scheduled execution is intentionally not enabled in this phase.

## Daily scheduler (Phase 13F)

- Migration `0012_reconciliation_schedule_runs.sql` adds a durable UTC-day execution record with status, attempts, lease expiry, linked reconciliation run, and bounded error text.
- The API process can run the daily worker when `RECONCILIATION_SCHEDULER_ENABLED=true`. It checks once per minute after `RECONCILIATION_SCHEDULER_UTC_TIME` (default `02:00` UTC), and a database claim prevents concurrent API replicas from starting the same date. Failed attempts retry after a five-minute cooldown; expired worker leases can be reclaimed.
- Enablement requires `BLNK_TRANSFER_API_KEY`, `RECONCILIATION_SCHEDULER_ACTOR_ID` identifying an active admin in `wallet_users`, and migrations 0010 and 0012. The scheduler is disabled by default; no environment secrets or live service settings were changed in this phase.
- `GET /v1/admin/reconciliation/schedule/runs` exposes the latest 50 scheduler executions to administrators. It is read-only.
- Execution is at-least-once across a process crash between saving the reconciliation run and marking the schedule complete; operators should check run history before manually recovering such an ambiguous execution. The daily schedule record itself is unique per UTC date.
- This worker generates a reconciliation run only. It does not email, WhatsApp, or otherwise distribute reports because recipient preferences and a notification delivery channel have not been configured. No ledger mutations or automated corrections are performed.
- The generated report remains limited to wallet transfers and synthetic funding; it is not a complete financial-close report. Apply migration 0012 only after the normal deployment approval process.


## Reconciliation alerts (Phase 13G)

- Migration `0013_reconciliation_alerts.sql` adds an alert record for each distinct finding when a reconciliation run is persisted. Alert creation is in the same database transaction as the run and finding history.
- `GET /v1/admin/reconciliation/alerts?severity=critical&state=open` lists up to 100 alerts, ordered by severity and recency. Filters are optional; accepted severities are `critical`, `high`, `medium`; states are `open`, `acknowledged`.
- `GET /v1/admin/reconciliation/alerts/policies` lists the current built-in finding-to-severity policy. Critical: missing ledger, invalid reference/amount, duplicate references, amount mismatch, currency mismatch. High: precision, source, destination, and status mismatches. Medium: ledger record without an application record.
- `POST /v1/admin/reconciliation/alerts/{id}/acknowledge` acknowledges an alert as the authenticated administrator and writes `reconciliation.alert_acknowledged` to the security audit log. Repeated acknowledgement is idempotent.
- All alert endpoints are admin-only. Alert records include only reconciliation references, finding codes, currency, application status, severity and acknowledgement metadata. The default delivery status is `not_configured`.
- No email, WhatsApp, push, webhook, or other external notification is sent. No recipients or delivery credentials have been configured. Delivery state fields reserve room for a later, separately approved delivery integration; they do not represent a sent notification.
- The policy is currently built into the service and exposed read-only; changing severity requires a reviewed code change. Alerts are operational signals, not proof of fraud or a determination that a transaction is invalid. The underlying reconciliation scope remains limited to wallet transfers and synthetic funding.
- Apply migrations `0011` and `0013` before creating new reconciliation runs with this version; they are not applied automatically. The scheduler preflight requires migrations `0010` through `0013`.


## Notification recipients and transactional outbox (Phase 13H)

Migration `0014_reconciliation_notification_outbox.sql` adds an admin-managed recipient registry, durable delivery outbox, and append-only delivery-attempt history. It is not applied automatically.

Admin endpoints:
- `GET /v1/admin/reconciliation/notifications/recipients` lists up to 200 configured recipients.
- `POST /v1/admin/reconciliation/notifications/recipients` accepts `{ "channel": "whatsapp|email|webhook", "address": "...", "minimum_severity": "critical|high|medium" }`.
- `POST /v1/admin/reconciliation/notifications/recipients/{id}/disable` disables a recipient.
- `POST /v1/admin/reconciliation/notifications/recipients/{id}/enable` re-enables a recipient.
- `GET /v1/admin/reconciliation/notifications/deliveries?status=pending` lists up to 100 queued delivery records.

When a reconciliation run creates alerts, matching enabled recipients are selected by minimum severity and a deterministic outbox row is inserted in the same PostgreSQL transaction. Duplicate alert/recipient pairs are prevented by a unique constraint. Recipient changes are audited. Supported address validation requires international digits-only WhatsApp numbers, syntactically valid email addresses, and HTTPS webhook URLs without embedded credentials, query strings, or fragments; literal private/loopback webhook IPs are rejected.

**Delivery is not active in this phase.** Outbox rows remain `pending`; no WhatsApp, email, or webhook requests are sent. The schema records attempts and supports bounded retry scheduling, but the dispatch worker and provider-specific adapters require a separately tested and configured phase. No channel credentials are requested or stored here. Do not interpret a queued record as a delivered notification. Applying migration `0014` is required before reconciliation runs can enqueue notifications; the optional scheduler preflight also checks these tables.

### Phase 13I1 — durable dispatch worker core

The notification outbox now has a tested dispatch-worker core and PostgreSQL queue implementation. Workers claim one due row at a time with `FOR UPDATE SKIP LOCKED`, lease it, increment its attempt number, and fence completion/failure updates using the exact lease timestamp so a worker whose lease was superseded cannot overwrite a newer worker's result. Accepted sends become `sent`; explicitly retryable provider failures use bounded exponential backoff; permanent failures and exhausted retries become `dead_letter`. Every outcome is appended to the immutable attempts table.

This phase does **not** enable a background worker or send any notifications. Provider adapters (Momken WhatsApp, SMTP email, and SSRF-safe signed webhooks), runtime configuration, and operational enablement remain separate work. A crash after a provider accepts a request but before the database records acceptance can still cause a retry; provider-side idempotency is required to reduce duplicate delivery, and network delivery is not exactly-once. Migration `0014` remains unapplied.

### Phase 13I2 — notification provider adapters

Provider adapters are now available behind a channel dispatcher:

- **Momken WhatsApp:** HTTPS `POST /v1/messages`, tenant bearer key, `reconciliation_alert` channel, bounded response parsing, and accepted-message ID verification.
- **SMTP email:** authenticated SMTP with mandatory STARTTLS (TLS 1.2+ by default), validated sender/recipient addresses, and bounded connection/deadline handling.
- **Webhook:** HTTPS only, HMAC-SHA256 `X-Momken-Signature`, delivery ID as `Idempotency-Key`, redirects disabled, DNS resolution checks, and connection-time IP pinning with rejection of private, local, shared, documentation, benchmarking, and special-purpose ranges.

HTTP 429/5xx and transient transport errors are retryable; invalid configuration, rejected recipient requests, unsafe webhook destinations, and other non-2xx responses are permanent. Network failure after request transmission is inherently ambiguous and may be retried; receivers should deduplicate using the delivery ID. SMTP has no universal provider idempotency guarantee.

**Adapters are not wired into the API or worker in this phase.** No credentials were read or configured, no external requests were sent, and no delivery worker was enabled. Runtime configuration, secret-store integration, worker lifecycle/metrics, and explicit operational enablement remain a separate phase. Migration `0014` remains unapplied.

### Phase 13I3 — opt-in worker runtime and provider configuration

The API can now host the bounded notification dispatch pool when explicitly enabled. Configuration:

- `RECONCILIATION_DELIVERY_ENABLED=false` (default; must be explicitly set to `true`)
- `RECONCILIATION_DELIVERY_WORKERS=2` (1–16)
- `RECONCILIATION_DELIVERY_MAX_ATTEMPTS=5` (1–20)
- WhatsApp uses the existing `WA_MOMKEN_BASE_URL` and `WA_MOMKEN_API_KEY` configuration (and its existing OTP-secret pairing validation).
- Optional SMTP requires `SMTP_HOST`, `SMTP_USERNAME`, `SMTP_PASSWORD`, and `SMTP_FROM` together; `SMTP_PORT` defaults to 587.
- Optional webhooks require `WEBHOOK_HMAC_SECRET` of at least 32 characters.

Enabling dispatch requires a dedicated `BLNK_TRANSFER_API_KEY` because reconciliation routes and alert creation are only mounted with that integration, plus migrations 0010–0014 including the attempts table. Startup fails closed if these prerequisites or provider configuration are missing. Worker count and retry attempts are bounded; polling is every two seconds; shutdown is context-aware. Worker errors are logged without logging recipient addresses, message bodies, or credentials.

The worker remains disabled by default in `.env.example`. This change does not apply migrations, change live environment variables, restart services, or send any external messages. Operators must first apply migrations 0010–0014 in the correct environment, configure provider secrets in its secret store, validate recipients and provider contracts, then explicitly enable delivery. There is not yet a dedicated metrics endpoint or a per-attempt admin API; delivery status remains available through the existing admin deliveries endpoint, with immutable attempt rows retained for operational investigation.

### Phase 13I4 — notification operations and delivery observability

Admin-only operational endpoints now include:

- `GET /v1/admin/reconciliation/notifications/deliveries?status=failed&channel=whatsapp` — filter the bounded delivery list by status and/or channel.
- `GET /v1/admin/reconciliation/notifications/deliveries/stats` — aggregate counts for pending, processing, sent, failed, dead-letter, and total.
- `GET /v1/admin/reconciliation/notifications/deliveries/{id}/attempts` — immutable attempt history, newest first.
- `POST /v1/admin/reconciliation/notifications/deliveries/{id}/retry` — expedite a delivery already in `failed` state by setting its next attempt time to now. This is audited transactionally.

Manual retry intentionally does not reset the attempt counter or rewrite attempt history. Only `failed` items can be expedited; `dead_letter` items are not manually reactivated in this phase because doing so safely requires an explicit retry-generation model while preserving the unique immutable `(delivery_id, attempt_number)` history. The worker still enforces the configured maximum attempts. Provider message IDs and stable error codes are exposed in attempt records; credentials, recipient addresses, and message bodies are not included in the attempts response. All endpoints require an authenticated admin and return no-store responses.

No database migration is required. No services were restarted and no notification delivery was triggered by this change.

## Phase 13J — merchant purchase refunds and reconciliation

Merchant refunds are represented as separate, purchase-linked financial operations; the original purchase is never edited or deleted.

- `POST /v1/merchant/purchases/{id}/refund` is restricted to an active, phone-verified merchant. The merchant supplies its own source wallet, an exact positive minor-unit amount, currency, and `Idempotency-Key`; the purchase ID comes from the route.
- The authorizer verifies that the merchant owns the original applied purchase, the source wallet is the original merchant destination balance, and the customer destination wallet is the original purchase source. Both wallets must be active, ready, and in the original currency.
- Refund amounts use the original purchase precision and currency-policy version. A precision change between purchase and refund fails closed. Partial refunds are allowed, but the sum of initiating, pending, applied, and unknown refunds is reserved against the original purchase amount under a row lock. Rejected refunds release their reservation.
- Refunds reuse the tested transfer hold/commit lifecycle with the `purchase_refund_` reference namespace and Blnk metadata linking both refund and original purchase. Timeout/ambiguous outcomes remain `unknown`; the service does not create a new financial operation on retry.
- `GET /v1/admin/purchase-refunds/reconciliation` lists pending refund records; `POST /v1/admin/purchase-refunds/reconciliation/{id}` reconciles one refund against Blnk. The application reconciliation extract now includes `wallet_purchase_refunds`; customer and merchant statement history includes applied refunds.
- Migration `0035_merchant_purchase_refunds.sql` creates the refund ledger-of-record table and indexes. API startup fails closed until migration 0035 is present. It has not been applied by this implementation phase.

This feature does not reverse fees, perform FX refunds, or support refunds to a different customer wallet. It does not establish settlement finality or replace a financial close. No production migration, service restart, deployment, or live-money operation was performed.
