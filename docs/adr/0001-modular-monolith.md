# ADR 0001: Start with a Modular Monolith

- Status: Accepted
- Date: 2026-12-06

## Context

The platform needs clear domain boundaries and reliable financial workflows, but the initial team and product scope do not justify distributed microservices.

## Decision

Use a Go modular monolith with explicit module boundaries. Keep the application database and Blnk's ledger database separate. Use Blnk as the financial ledger rather than implementing a second balance engine.

## Consequences

- Simpler local development and deployment.
- Stronger transactional boundaries inside application-owned data.
- Module boundaries and ownership must be enforced in code review and tests.
- Blnk availability becomes a dependency for financial operations; non-financial workflows should degrade safely.
- Services may be extracted later only when scaling or organizational needs justify it.
