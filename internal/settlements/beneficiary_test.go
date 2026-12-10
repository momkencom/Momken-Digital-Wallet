package settlements

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestCreateBeneficiaryRequiresOpaqueReferenceAndValidProviderKey(t *testing.T) {
	valid := CreateBeneficiaryRequest{ActorID: "maker", MerchantUserID: "merchant-1", ProviderKey: "sandbox", ProviderReference: "token_ref_12345678", IdempotencyKey: "beneficiary-create-1"}
	if err := validateCreateBeneficiary(valid); err != nil {
		t.Fatalf("valid beneficiary request rejected: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*CreateBeneficiaryRequest)
	}{
		{"raw account number", func(v *CreateBeneficiaryRequest) { v.ProviderReference = "1234567890123456" }},
		{"invalid provider", func(v *CreateBeneficiaryRequest) { v.ProviderKey = "Sandbox Provider" }},
		{"missing merchant", func(v *CreateBeneficiaryRequest) { v.MerchantUserID = " " }},
		{"missing idempotency", func(v *CreateBeneficiaryRequest) { v.IdempotencyKey = "" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := valid
			tc.mutate(&v)
			if err := validateCreateBeneficiary(v); !errors.Is(err, ErrInvalidRequest) {
				t.Fatalf("expected invalid request, got %v", err)
			}
		})
	}
}

func TestBeneficiaryVerificationRequiresIndependentCheckerAndPendingState(t *testing.T) {
	if err := validateBeneficiaryVerification("pending", "maker", "checker"); err != nil {
		t.Fatalf("independent checker rejected: %v", err)
	}
	if !errors.Is(validateBeneficiaryVerification("pending", "maker", "maker"), ErrBeneficiarySelfApproval) {
		t.Fatal("maker must not verify own beneficiary")
	}
	if !errors.Is(validateBeneficiaryVerification("verified", "maker", "checker"), ErrInvalidState) {
		t.Fatal("already verified beneficiary must not be verified again")
	}
}

func TestBeneficiaryReferenceCannotBeEditedAfterSubmission(t *testing.T) {
	if beneficiaryTransitionAllowed("pending", "verified") {
		t.Fatal("verification is an approval action, not a generic status transition")
	}
	if beneficiaryTransitionAllowed("verified", "pending") {
		t.Fatal("verified reference must never be replaced in place")
	}
	if beneficiaryTransitionAllowed("disabled", "verified") {
		t.Fatal("disabled reference must not be reactivated")
	}
	if !beneficiaryTransitionAllowed("verified", "disabled") {
		t.Fatal("verified beneficiary may be disabled")
	}
}

func TestBeneficiaryMigrationHasAppendOnlyEvidenceAndMakerChecker(t *testing.T) {
	b, err := os.ReadFile("../../migrations/0043_merchant_beneficiary_onboarding.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(b)
	for _, part := range []string{"wallet_merchant_beneficiary_events", "wallet_beneficiary_guard", "wallet_beneficiary_events_immutable", "wallet_beneficiary_events_no_truncate", "admin.merchant_beneficiaries.manage", "admin.merchant_beneficiaries.verify", "NEW.verified_by=OLD.created_by", "request_fingerprint"} {
		if !strings.Contains(sql, part) {
			t.Errorf("migration missing %q", part)
		}
	}
	for _, raw := range []string{"account_number", "iban", "routing_number", "swift_code"} {
		if strings.Contains(sql, raw) {
			t.Errorf("must not store raw bank field %q", raw)
		}
	}
}

func TestVerificationEvidenceRejectsRawBankIdentifiers(t *testing.T) {
	for _, value := range []string{"1234567890123456", "GB29NWBK60161331926819", "GB29 NWBK 6016 1331 9268 19"} {
		if !isRawBankIdentifier(value) {
			t.Errorf("raw bank identifier accepted: %q", value)
		}
	}
	for _, value := range []string{"provider-case-1234", "kyc-review-2026-001", "sandbox-beneficiary-check"} {
		if isRawBankIdentifier(value) {
			t.Errorf("opaque evidence reference rejected: %q", value)
		}
	}
}
