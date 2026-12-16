# Universal phone-only OTP login — design

Date: 2026-12-16
Status: Approved direction; implementation in progress on isolated branches.

## Intent
Replace password-first login with one phone-only entry flow. The user enters only a nine-digit Yemen mobile number beginning with 7. The country prefix is fixed at +967 and is never editable. OTP proves control of the phone; it does not grant roles, KYC approval, merchant approval, or staff access.

## User experience
1. One login page asks for a local number matching ^7[0-9]{8}$ and displays a fixed +967 prefix.
2. The server starts an OTP challenge through the existing Momken WhatsApp sender.
3. The same page advances to a six-digit code field.
4. On successful verification, the server resolves the account and returns the next action:
   - Active existing account: create a normal authenticated session; the client routes by server-returned role/status.
   - Existing pending/ineligible account: do not issue a privileged session; return a safe pending/review state.
   - Unknown phone: create a limited, short-lived onboarding continuation; user completes individual KYC or submits merchant/agent enrollment. Staff/admin accounts remain provisioned and approved by administrators only.
5. Existing KYC and account approval policies remain authoritative.

## Phone contract
- UI accepts ASCII digits only, exactly nine characters, first digit 7.
- Fixed country prefix: +967.
- Canonical stored identifier: +9677XXXXXXXX (E.164).
- WhatsApp recipient: 9677XXXXXXXX (without plus), consistent with current provider contract.
- API independently enforces the same local-number contract. It must not accept caller-selected country codes for this login flow.
- Arabic-Indic digit conversion is not included in this first contract.

## Security and privacy
- Use the existing Momken WhatsApp service; no provider fallback, demo code, fixed OTP, or OTP response echo.
- OTPs are cryptographically random, HMAC-hashed at rest, short-lived, single-use, and attempt-limited.
- Rate limits and resend cooldown apply by IP and normalized phone. Responses for unknown and known numbers must not reveal account existence.
- Challenge is bound to phone, purpose, client context, and expiry. Verification consumes it atomically.
- OTP verification authenticates only phone possession. Role and status come from the authoritative wallet user record. Unknown-number onboarding gets no wallet session or role until registration policy completes.
- Admin, operations and employee identities cannot be self-created. Merchant/agent self-enrollment is pending approval.
- No production deployment, migration application, or real OTP send as part of this code change without separate explicit approval.

## Existing implementation findings
- Backend already has a WhatsApp OTP sender and wallet_phone_otp_challenges, but that table requires user_id referencing an existing wallet user.
- Existing /v1/auth/phone/login/otp is deliberately HTTP 410 and login completion expects a prior password-based challenge.
- Existing LoginWithPhoneAndPassword checks password before issuing login OTP.
- Existing registration creates password-backed users; anonymous pre-registration OTP needs a distinct pre-auth challenge store or carefully designed nullable/temporary principal. Do not bypass the foreign key or create a normal user before phone verification.
- Frontend has a Next.js proxy route for /v1/auth/phone/login/verify and a wallet client with login/register UI; current phone login contract assumes password-derived challenge.

## Approaches considered
1. Direct account lookup before OTP (not selected): simple reuse of the existing challenge table, but unknown-number onboarding is awkward and account enumeration/timing differences are easier to introduce.
2. Anonymous pre-auth challenge, resolve account after OTP (selected): create a dedicated challenge keyed by normalized phone and purpose, without a wallet-user foreign key; only after atomic OTP verification resolve the phone to an account or return a restricted onboarding continuation. Best fit for one universal flow and privacy.
3. Temporary user row before OTP (not selected): reuses existing table by inserting an incomplete user, but pollutes identity records, complicates cleanup and risks granting customer semantics before verification.

## Implementation boundaries
- Keep Go backend, PostgreSQL, existing Redis rate limiter, Momken WhatsApp sender, Next.js 16 / React 19 frontend.
- Extend backend auth/phoneverification and add migration(s) for anonymous pre-auth challenges.
- Keep one login page with progressive phone → OTP → onboarding/session states; no password field on sign-in path.
- Do not change financial workflows, wallet ledger, transfer rules, or unrelated registration policy.
- Add tests before implementation for number validation, known/unknown account privacy, challenge expiry/attempts/one-time use, role/status routing and enrollment restrictions.
- Deployment and merge remain separate approval gates.
