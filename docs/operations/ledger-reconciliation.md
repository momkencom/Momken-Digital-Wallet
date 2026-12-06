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
