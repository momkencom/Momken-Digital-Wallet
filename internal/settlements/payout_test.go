package settlements

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestPayoutRequestRequiresApprovedBatchLatestMatchedReconciliationAndVerifiedBeneficiary(t *testing.T) {
	base := CreatePayoutRequest{ActorID: "maker", BatchID: "batch-1", BeneficiaryReference: "beneficiary-token-1", IdempotencyKey: "payout-1"}
	valid := PayoutEligibility{BatchStatus: "approved", LatestReconciliationStatus: "matched", BeneficiaryStatus: "verified", BeneficiaryMerchantID: "merchant-1", BatchMerchantID: "merchant-1"}
	if err := validatePayoutRequest(base, valid); err != nil {
		t.Fatalf("valid payout request rejected: %v", err)
	}
	cases := []struct {
		name        string
		eligibility PayoutEligibility
	}{
		{"unapproved batch", PayoutEligibility{BatchStatus: "draft", LatestReconciliationStatus: "matched", BeneficiaryStatus: "verified", BeneficiaryMerchantID: "merchant-1", BatchMerchantID: "merchant-1"}},
		{"latest reconciliation not matched", PayoutEligibility{BatchStatus: "approved", LatestReconciliationStatus: "exception", BeneficiaryStatus: "verified", BeneficiaryMerchantID: "merchant-1", BatchMerchantID: "merchant-1"}},
		{"unverified beneficiary", PayoutEligibility{BatchStatus: "approved", LatestReconciliationStatus: "matched", BeneficiaryStatus: "pending", BeneficiaryMerchantID: "merchant-1", BatchMerchantID: "merchant-1"}},
		{"beneficiary belongs to another merchant", PayoutEligibility{BatchStatus: "approved", LatestReconciliationStatus: "matched", BeneficiaryStatus: "verified", BeneficiaryMerchantID: "merchant-2", BatchMerchantID: "merchant-1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := validatePayoutRequest(base, tc.eligibility); !errors.Is(err, ErrPayoutNotEligible) {
				t.Fatalf("expected not eligible, got %v", err)
			}
		})
	}
}

func TestPayoutStateTransitionsAreExplicitAndExecutionDisabled(t *testing.T) {
	for _, tc := range []struct {
		from, to string
		allowed  bool
	}{
		{"queued", "processing", true}, {"processing", "paid", true}, {"processing", "failed", true},
		{"processing", "unknown", true}, {"failed", "queued", false}, {"paid", "queued", false},
	} {
		if got := payoutTransitionAllowed(tc.from, tc.to); got != tc.allowed {
			t.Errorf("transition %s -> %s = %v, want %v", tc.from, tc.to, got, tc.allowed)
		}
	}
	if payoutExecutionEnabled {
		t.Fatal("payout execution must remain disabled until a provider and beneficiary verification flow are approved")
	}
}

func TestPayoutMigrationDefinesTokenizedBeneficiariesAndAppendOnlyLifecycle(t *testing.T) {
	migration, err := os.ReadFile("../../migrations/0042_merchant_payout_orchestration.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(migration)
	for _, fragment := range []string{"wallet_merchant_payout_beneficiaries", "provider_reference", "verified", "wallet_merchant_payouts", "idempotency_key", "reconciliation_run_id", "queued", "processing", "paid", "failed", "unknown", "append-only", "admin.merchant_payouts.manage", "admin.merchant_payouts.approve"} {
		if !strings.Contains(sql, fragment) {
			t.Errorf("payout migration missing %q", fragment)
		}
	}
	for _, fragment := range []string{"account_number", "iban", "routing_number"} {
		if strings.Contains(sql, fragment) {
			t.Errorf("migration must not store raw bank data field %q", fragment)
		}
	}
}
