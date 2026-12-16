# Phone verification with Momken WhatsApp

## Provider and API contract

The development and initial production provider is the first-party Momken WhatsApp service at `https://wa.momken.com`. Do not use Meta Cloud API or another messaging provider as a fallback.

The wallet backend calls the business tenant endpoint:

- `POST https://wa.momken.com/v1/messages`
- `Authorization: Bearer momken_live_...`
- JSON body: `{ "to": "9677XXXXXXXX", "message": "...", "channel": "device_pairing" }`
- Required business API-key scope: `messages:send`

The provider's HTTP `202` response means accepted by the WhatsApp gateway, not delivered or read. The wallet records `accepted` rather than claiming delivery. A network/response ambiguity is recorded as `unknown`; the user can still verify if the message arrives. Definite provider failures mark the challenge failed.

The service uses the business's own linked WhatsApp device. It does not call Meta Cloud API. A tenant-specific business key must be generated in the Momken WhatsApp control plane and stored as `WA_MOMKEN_API_KEY`; do not use an administrator token or the ChatGPT connector session as an application credential.

## OTP lifecycle

The customer must be authenticated to the wallet before attaching or changing a phone number.

1. `POST /v1/auth/phone/otp` with `{ "phone": "712345678" }` requests a code.
2. The backend normalizes supported Yemen mobile input to `+9677XXXXXXXX` and sends to `9677XXXXXXXX` through Momken WhatsApp.
3. A cryptographically random six-digit code expires after five minutes.
4. The database stores only an HMAC-SHA256 digest using `PHONE_OTP_HASH_SECRET` (minimum 32 characters). The raw code is never returned, persisted, or logged.
5. `POST /v1/auth/phone/verify` with `{ "phone": "712345678", "code": "123456" }` consumes the challenge once and writes `phone_e164` and `phone_verified_at` to the authenticated user.
6. `/v1/auth/me`, registration, and login user objects expose the verified phone fields after migration 0008 has been applied.

Controls:

- Five-minute code expiry and five attempts per challenge.
- 60-second resend cooldown for the same user and phone.
- Maximum ten OTP requests per wallet user per day and five per phone number per day.
- A phone number already verified by another wallet user cannot be claimed.
- Invalid, expired, consumed, and exhausted challenges fail closed.
- OTP challenges are deleted after 30 days during subsequent request processing.
- Audit events record request and successful verification without recording the OTP.

## Configuration

```dotenv
WA_MOMKEN_BASE_URL=https://wa.momken.com
WA_MOMKEN_API_KEY=momken_live_...
PHONE_OTP_HASH_SECRET=<at-least-32-random-characters>
```

Keep both secrets in the development/production secret store; never commit them or place them in Flutter/web clients. The API starts with OTP delivery disabled when both values are absent. Configuring only one is rejected at startup.

Apply migrations `0008_recipient_identifiers.sql` and `0009_phone_otp_challenges.sql` before enabling OTP routes. The API does not auto-run migrations.

## Operational prerequisites and limitations

- The Momken WhatsApp business API key must include `messages:send` and belong to the intended business account.
- The business's per-tenant WhatsApp device must be paired and connected. A disconnected device returns unavailable; no alternate provider is used.
- Obtain user opt-in for WhatsApp verification messages and honor opt-outs.
- A `202 accepted` response is not a delivery receipt. Delivery/read receipts are not required for code verification; only the submitted code proves possession of the number.
- No real OTP was sent during automated tests. The adapter is verified with a local HTTPS test server.


## Anonymous phone-only login (new pre-auth flow)

The wallet also supports a separate unauthenticated login challenge. It must not reuse
`wallet_phone_otp_challenges`, because that legacy table requires a `wallet_users`
foreign key and is reserved for authenticated phone enrollment and existing login MFA.

1. `POST /v1/auth/phone/preauth/otp` accepts only the nine ASCII local digits
   `7[0-9]{8}`, for example `777454765`. It rejects a country prefix, whitespace,
   separators, and non-ASCII digits.
2. The backend canonicalizes the value to `+9677XXXXXXXX`, stores the challenge in
   `wallet_phone_pre_auth_challenges` (no user foreign key), and sends the OTP to
   `9677XXXXXXXX` through the existing Momken WhatsApp sender.
3. The initiation endpoint does not look up a wallet account. Its response shape is
   independent of whether the phone is registered; it returns challenge metadata only.
4. `POST /v1/auth/phone/preauth/verify` accepts the local phone, challenge ID, and
   six-digit code. The database row is locked and consumed in one transaction.
5. After successful phone proof, the backend resolves the phone against the authoritative
   `wallet_users` table. Only active, phone-verified, provisioned roles receive a normal
   access/refresh session. Unknown phones receive `onboarding_required: true` without
   a wallet identity, role, access token, refresh token, or session.
6. Pending, suspended, unverified, and unprovisioned-role accounts do not receive a
   normal session. Staff and admin accounts are never self-created or promoted by OTP.

Additional controls:

- A dedicated challenge table and purpose prevent cross-use with phone enrollment,
  existing-account login MFA, or password recovery.
- Five-minute expiry, five attempts per challenge, 60-second per-phone resend cooldown,
  and at most five pre-auth requests per phone per day.
- Redis API middleware limits pre-auth OTP requests by client IP to 3/minute and
  verification attempts to 10/5 minutes. The proxy forwards only the trusted client IP.
- Challenge codes are stored only as HMAC digests; the API never returns or logs OTPs.
- Automated tests use a fake sender; no real WhatsApp OTP is sent by CI.

For an unknown number, successful OTP proof creates only a provisional `customer`
record with `pending_verification` status and a verified phone. It does not create a
wallet, Blnk identity, or session. A cryptographically random continuation token is
returned once; only its SHA-256 hash is persisted in
`wallet_onboarding_continuations`, bound to the provisional user and canonical phone,
and expires after ten minutes.

The customer submits identity details through
`POST /v1/kyc/onboarding/cases` with that continuation token. The service resolves
the token to the provisional user, encrypts legal name/date of birth, stores only the
document suffix and keyed fingerprint, and submits the KYC case. In PostgreSQL, the
continuation row is locked, the KYC case is inserted under a transaction-local
continuation guard, and the continuation is consumed in the same transaction.
The KYC trigger permits a `pending_verification` customer only when that exact live
continuation is present; ordinary KYC submissions still require an active account.

The KYC review process remains manual and dual-control: a reviewer proposes verification
with evidence, and a different checker approves it. Checker approval moves the customer
to `pending_activation`, not `active`. The activation orchestrator creates the Blnk
identity and YER/SAR/USD balances, verifies all three are ready, and only then changes
the account to `active`. An ambiguous Blnk outcome leaves the account pending and
requires reconciliation; it is never retried automatically. Phone-only Blnk identities
use `phone_number` and omit `email_address`. The frontend keeps the continuation in
memory only and does not set wallet session cookies for the onboarding path.
