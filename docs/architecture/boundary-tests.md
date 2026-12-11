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
