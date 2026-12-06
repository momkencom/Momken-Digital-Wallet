# Ledger reconciliation matching engine (Phase 13A)

This phase adds a deterministic, read-only matching core in `internal/reconciliation`.
It compares normalized application posting records with normalized Blnk transaction
records by reference and reports missing records, duplicate references, and field
mismatches (integer amount, precision, currency, source, destination, and status).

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
