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
