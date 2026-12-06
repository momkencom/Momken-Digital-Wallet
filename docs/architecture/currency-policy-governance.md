# Currency policy governance

Currency precision and limits are business-controlled parameters; the application ships no approved values for YER, SAR or USD.

## Maker-checker workflow

1. An authenticated administrator creates an immutable draft with currency, positive integer precision, integer minimum and maximum amounts (up to 78 digits), and the supported `reject` rounding mode.
2. A different administrator approves the draft. The creator cannot approve their own policy.
3. Approval atomically retires the prior approved policy for that currency and activates the new version. The old policy receives an `effective_to` timestamp; the new policy records approver and approval/effective timestamps.
4. Every transfer and synthetic funding operation stores the exact policy version used. The ledger precision is read only from the currently effective approved policy.

Draft endpoint: `POST /v1/admin/currency-policies`
List endpoint: `GET /v1/admin/currency-policies?currency=YER`
Approval endpoint: `POST /v1/admin/currency-policies/YER/2/approve`

All endpoints require a valid bearer session and the `admin` role. Policy changes are recorded in `wallet_security_audit`. There is no API to edit or delete a draft; create a new version if a draft must be superseded. Approval is immediate and takes effect at the approval timestamp. Future-dated activation is deliberately not supported in this version.

No actual currency precision values are proposed or seeded. The initial migration's placeholder drafts have no maker identity and cannot be approved; create a new draft version with an administrator account.
