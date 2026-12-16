# Universal Phone-Only OTP Login Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver a universal, passwordless wallet login using a fixed Yemen prefix (+967), a nine-digit local mobile number beginning with 7, and WhatsApp OTP.

**Architecture:** Use an anonymous pre-authentication challenge that is not linked to a wallet user. After OTP verification, resolve the normalized phone against the authoritative user store; active accounts receive a normal session, unknown phones receive only a limited onboarding continuation, and staff/admin identities remain administrator-provisioned. The Next.js client presents one progressive phone → OTP → KYC/session page and never decides authorization.

**Tech Stack:** Go, PostgreSQL, Redis rate limiter, existing Momken WhatsApp sender, Next.js 16, React 19, Vitest, Go testing.

**Spec:** docs/superpowers/specs/2026-12-16-universal-phone-otp-login-design.md

## Global Constraints
- Fixed country prefix +967; local phone input is exactly nine ASCII digits and matches ^7[0-9]{8}$.
- Canonical stored phone is +9677XXXXXXXX; WhatsApp destination is 9677XXXXXXXX.
- No password is required or displayed in the sign-in flow.
- OTP is phone-possession proof only; it never grants or changes a role or approval status.
- No demo OTP, fixed test code, or OTP echo in API responses.
- Use the existing Momken WhatsApp provider; no alternate provider.
- Keep employee, operations and admin accounts administrator-provisioned; merchant/agent enrollment remains pending approval.
- Do not deploy, apply production migrations, send real OTPs, or merge to main without explicit approval.

## Review Focus
- Unknown vs existing phone response timing/body must not reveal whether an account exists.
- Pending, suspended, unverified, or disabled accounts must not receive active wallet sessions.
- Concurrent OTP verification attempts must consume a challenge only once.
- Non-ASCII digits, prefixed international input, spaces, and malformed phone values must fail closed.
- An OTP for login must not be reusable for phone verification, password recovery, or enrollment.

---

### Task 1: Backend Yemen phone contract

**Files:**
- Modify: internal/recipients/identifier.go (or the existing canonical phone normalization source)
- Test: internal/recipients/identifier_test.go

**Interfaces:**
- Produces: NormalizeYemenLoginPhone(local string) (string, error), returning canonical +9677XXXXXXXX only for nine ASCII digits beginning with 7.

- [ ] Write tests for valid 777454765 and invalid 77745476, 7774547650, 677454765, +967777454765, spaces, and Arabic-Indic digits.
- [ ] Run the focused Go test and confirm the new helper is missing/fails.
- [ ] Implement the helper without changing broader recipient identifier compatibility used by existing transfers.
- [ ] Run go test ./internal/recipients and go test ./....
- [ ] Commit the phone contract.

### Task 2: Anonymous pre-auth challenge persistence and service

**Files:**
- Create: migrations/0021_phone_pre_auth_challenges.sql (choose the next unused migration after checking the branch)
- Modify: internal/phoneverification/service.go
- Modify: internal/phoneverification/postgres.go
- Test: internal/phoneverification/preauth_test.go
- Test: internal/phoneverification/postgres_integration_test.go (if DB integration harness supports it)

**Interfaces:**
- Add a distinct purpose constant PurposePreAuthLogin.
- Add a pre-auth challenge store interface whose row is keyed by opaque challenge ID and normalized phone, with no wallet_users foreign key.
- Produce: RequestPreAuthLogin(ctx context.Context, rawLocalPhone string) (PreAuthChallengeResult, error)
- Produce: VerifyPreAuthLogin(ctx context.Context, challengeID, rawLocalPhone, code string) error

- [ ] Write failing tests for accepted send, wrong phone, malformed local number, expiry, attempt exhaustion, and single-use consumption.
- [ ] Verify the tests fail for the missing pre-auth API.
- [ ] Add a dedicated table with phone_e164 CHECK ^[+]9677[0-9]{8}$, purpose, HMAC hash, delivery status, attempts, created/expiry/consumed timestamps; do not add a user foreign key.
- [ ] Implement atomic row-locked verification and reuse existing cryptographic OTP generation, HMAC hashing and Momken WhatsApp sender.
- [ ] Verify the test suite passes and run go test -race ./internal/phoneverification.

### Task 3: Resolve phone to account and issue only eligible sessions

**Files:**
- Modify: internal/auth/service.go
- Modify: internal/auth/postgres.go only if the existing phone lookup contract is insufficient
- Test: internal/auth/phone_login_test.go

**Interfaces:**
- Consume: pre-auth challenge verification from Task 2.
- Produce: BeginPhoneLogin(ctx context.Context, localPhone string) (challenge metadata, error)
- Produce: CompletePreAuthPhoneLogin(ctx context.Context, challengeID, localPhone, code string) (Result, error)

- [ ] Write tests for active customer, active merchant/agent, pending account, suspended account, unknown phone, and staff/admin policy.
- [ ] Verify expected failures before implementation.
- [ ] Verify OTP before resolving the phone; return the same public response shape for known and unknown phone numbers at the initiation stage.
- [ ] Issue normal access/refresh sessions only for accounts whose existing status and phone verification policies allow login; take role solely from the stored user.
- [ ] For unknown phones, return a restricted onboarding continuation without creating a wallet session or assigning a role.
- [ ] Ensure no user-existence details appear in errors, logs, or timing-sensitive response branches.
- [ ] Run go test ./internal/auth ./internal/phoneverification and go test -race ./....

### Task 4: HTTP routes, rate limiting and API contract

**Files:**
- Modify: internal/phoneverification/http.go
- Modify: cmd/api/auth_routes_integration_test.go
- Modify: cmd/api/route_contract_test.go
- Modify: docs/architecture/phone-verification.md

**Interfaces:**
- Add POST /v1/auth/phone/preauth/otp with body { "phone": "777454765" }.
- Add POST /v1/auth/phone/preauth/verify with body { "phone": "777454765", "challenge_id": "...", "code": "123456" }.
- Both endpoints are unauthenticated, rate-limited, CSRF/origin protected at the web proxy, and return Cache-Control: no-store.
- Initiation returns challenge_id, delivery_status, expires_at and resend_after, never the OTP.
- Verification returns either an eligible user/session or a restricted onboarding continuation.

- [ ] Write failing route contract tests for exact paths, methods, malformed bodies, 429 limits, no-store headers and generic initiation response.
- [ ] Run tests to verify they fail.
- [ ] Implement routes and wire the pre-auth service.
- [ ] Verify challenge purpose separation and rate limiting by IP and phone.
- [ ] Run go test ./cmd/api ./internal/phoneverification ./internal/auth and go test ./....

### Task 5: Next.js server proxy and phone validation

**Files:**
- Create: src/lib/auth/yemen-phone.ts
- Create: src/lib/auth/yemen-phone.test.ts
- Create: src/app/api/auth/phone/preauth/otp/route.ts
- Create: src/app/api/auth/phone/preauth/verify/route.ts
- Modify: middleware/session handling only if required for restricted onboarding
- Test: tests/api/auth-phone-preauth-routes.test.ts

**Interfaces:**
- Produce: normalizeYemenLocalPhone(input: string): string | null
- Proxy requests to the new backend endpoints; preserve same-origin checks, trusted client IP forwarding, no-store responses and HttpOnly cookie handling.
- The verify proxy sets normal session cookies only when the backend returns a complete eligible session; it must not set access cookies for onboarding continuations.

- [ ] Write failing Vitest tests for exact 9-digit validation and proxy response/cookie behavior.
- [ ] Run focused Vitest tests to verify failure.
- [ ] Implement the helper and route handlers.
- [ ] Run pnpm test and pnpm lint.

### Task 6: One-page phone → OTP → destination experience

**Files:**
- Modify: src/components/wallet-client.tsx (or the actual login component identified by the route tree)
- Modify: src/app page/router entry if login is split across route groups
- Test: e2e/phone-only-login.spec.ts

**Interfaces:**
- Consume the two proxy endpoints from Task 5.
- Display immutable +967 prefix and accept exactly nine digits beginning with 7.
- States: phone entry → OTP entry → authenticated dashboard or restricted KYC/enrollment continuation.
- Remove password from the login path; preserve password management/recovery routes outside sign-in only if required for account settings/legacy policy.

- [ ] Add E2E tests for fixed prefix, 9-digit validation, no password field, OTP request, successful existing-user routing, unknown-user KYC routing, and pending account handling.
- [ ] Verify E2E tests fail against the current UI.
- [ ] Implement progressive single-page state transitions and server-driven destination.
- [ ] Run pnpm test, pnpm lint, pnpm build and Playwright E2E suite.

### Task 7: Whole-system verification and review

**Files:**
- Review all changed backend/frontend files and migration docs.

- [ ] Run Go tests including race tests and go vet ./....
- [ ] Run frontend Vitest, lint, build and Playwright.
- [ ] Review for account enumeration, privilege escalation, OTP purpose confusion, cookie leakage and migration rollback safety.
- [ ] Verify CI workflows on both isolated branches.
- [ ] Prepare separate draft PRs for backend and frontend; do not merge or deploy.
