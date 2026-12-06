# Currency policy registry

Phase 07A introduces versioned, explicitly approved currency policies for YER, SAR and USD.

- Precision and integer amount bounds are business decisions. Migration `0005` creates draft version 1 rows with these fields unset; it intentionally does not seed assumed values.
- A transfer must resolve exactly one currently effective `approved` policy server-side. Caller-provided precision is not part of the transfer request.
- The only supported rounding mode in this phase is `reject`: amounts are exact positive integers and are never silently rounded or converted.
- The resolved policy version and precision are stored with the durable transfer reservation and included in its idempotency fingerprint.
- The application database stores policy metadata; Blnk remains the sole source of truth for balances and ledger transactions.
- No currency policy is active by default. Transfer execution remains unavailable until the business approves a policy with precision, min/max bounds, effective date, and approving operator.

## Approval workflow

Do not approve a policy by guessing currency decimal conventions. A controlled operator workflow must supply the approved precision and integer-unit bounds, and record an authenticated operator in `approved_by`. Approval should be performed through a separately authorized administrative workflow; direct SQL is not a supported production approval interface. Draft policy rows are inert and safe to deploy. The current schema permits only one approved policy row per currency at a time; retire the prior version before approving its successor.

## Scope boundary

This phase adds the schema and application policy lookup contract. It does not expose a transfer HTTP endpoint, activate any currency policy, apply migrations to a live database, or create/fund Blnk accounts. Synthetic funding is a separate follow-on sub-phase and must remain development-only.


Synthetic development funding is implemented as a separate admin-only path; see `synthetic-funding.md`. It requires a pre-funded, explicitly marked Blnk General Ledger source balance and an approved currency policy.
