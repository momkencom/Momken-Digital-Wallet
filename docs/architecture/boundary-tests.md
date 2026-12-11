# Architecture Boundary Tests

Run the focused guard with:

```sh
go test ./internal/architecture
```

The initial guard protects two foundational dependency rules:

1. `internal/platform` is shared technical infrastructure and must not import business-domain packages.
2. `internal/**` packages must not import the application composition root under `cmd/**`.

The composition root may depend on domain modules and platform infrastructure. Domain-to-domain dependencies are being inventoried and will be constrained with an explicit, reviewed allowlist before those existing seams are changed. This staged policy avoids falsely declaring the current codebase independent before its actual dependency graph is measured.

These tests are static architecture checks. They do not prove data ownership or independent deployability; those remain separate Phase 1 exit criteria.

## Initial module ownership catalog

The architecture test also requires every current domain package to have exactly one declared bounded-context owner:

| Bounded context | Current packages |
|---|---|
| Identity & Access | `auth`, `phoneverification` |
| Customer & Wallet | `wallets`, `recipients` |
| Payment Orchestration | `transfers`, `ledger`, `syntheticfunding` |
| Merchant | `partners`, `paylinks`, `purchases`, `fees` |
| Compliance & Policy | `kyc`, `limits`, `currencypolicies` |
| Settlement & Payout | `settlements`, `reconciliation` |
| Statements & Reporting | `statements` |

This is a first-pass package ownership map, not yet a complete table/column ownership inventory. Some workflows cross these contexts and must communicate through explicit ports/contracts during extraction; package ownership does not authorize direct access to another context's private data.
