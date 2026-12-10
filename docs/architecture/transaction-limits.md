# Transaction limits and velocity controls

## Policy model

Transaction limits are versioned by currency, actor role, and operation type. Supported currencies are YER, SAR, and USD. Supported operations are wallet transfers (customer or merchant), merchant purchases (customer), and merchant refunds (merchant). Policy terms use exact integer minor units and include a maximum per-operation amount, daily amount/count limits, and monthly amount/count limits.

Policy drafts are immutable. A different administrator must approve a draft; approval atomically retires the prior approved version. An approved disabled policy explicitly freezes the matching operation. The system does not invent or seed business limits: an operation with no currently approved policy fails closed.

## Reservation lifecycle

A durable reservation is created before the Blnk ledger operation. The unique operation ID makes retries idempotent; changing actor, role, operation type, currency, or amount conflicts. Reservations count against daily and monthly velocity while reserved or applied. An applied posting retains its reservation; a definitively rejected posting releases it. An ambiguous ledger outcome keeps the reservation until reconciliation determines the outcome.

Daily and monthly windows use UTC. Reservation records and policy terms are protected by database triggers against deletion or financial mutation. Releasing a reservation is a one-way state transition and does not permit replaying the same operation ID.

## Operational requirements

- Apply migration 0039 before starting the API.
- Configure and independently approve a policy for every currency/actor-role/operation combination before enabling that flow.
- Review daily/monthly caps against regulatory, operational, and customer-support requirements; these initial policies are not seeded defaults.
- Monitor blocked operations and unresolved reservations. Do not manually delete or edit reservation rows.
- Policy changes require a new version and independent approval; never edit approved terms in place.

## API

- GET /v1/admin/transaction-limit-policies
- POST /v1/admin/transaction-limit-policies
- POST /v1/admin/transaction-limit-policies/{currency}/{actor_role}/{operation_type}/{version}/approve

Read requires admin.transaction_limits.read; draft creation and approval require admin.transaction_limits.manage.
