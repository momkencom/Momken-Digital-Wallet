package purchases

import (
	"context"
	"errors"
	"math/big"
	"testing"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/transfers"
)

type refundPolicyFake struct {
	policy transfers.Policy
	err    error
}

func (f refundPolicyFake) ActivePolicy(context.Context, string) (transfers.Policy, error) {
	return f.policy, f.err
}

func TestValidateRefundAmountUsesExactRemainingPurchaseAmount(t *testing.T) {
	tests := []struct {
		name     string
		original string
		reserved string
		request  string
		wantErr  bool
	}{
		{"partial refund", "10000", "2500", "3000", false},
		{"exact remaining", "10000", "2500", "7500", false},
		{"over refund", "10000", "2500", "7501", true},
		{"already fully reserved", "10000", "10000", "1", true},
		{"reserved exceeds original", "10000", "10001", "1", true},
		{"zero refund", "10000", "0", "0", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			original, _ := new(big.Int).SetString(tt.original, 10)
			reserved, _ := new(big.Int).SetString(tt.reserved, 10)
			request, _ := new(big.Int).SetString(tt.request, 10)
			err := validateRefundAmount(original, reserved, request)
			if tt.wantErr && !errors.Is(err, ErrRefundLimitExceeded) {
				t.Fatalf("expected refund limit error, got %v", err)
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected refund validation error: %v", err)
			}
		})
	}
}

func TestRefundPolicyUsesOriginalCurrencyPrecisionButAllowsSmallPartialRefunds(t *testing.T) {
	base := refundPolicyFake{policy: transfers.Policy{
		Version: 9, Currency: "YER", Precision: 100,
		MinAmount: big.NewInt(500), MaxAmount: big.NewInt(500000), RoundingMode: "reject",
	}}
	got, err := NewRefundPolicyProvider(base).ActivePolicy(context.Background(), "YER")
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 9 || got.Currency != "YER" || got.Precision != 100 || got.RoundingMode != "reject" {
		t.Fatalf("refund policy must preserve currency version and precision: %+v", got)
	}
	if got.MinAmount.Cmp(big.NewInt(1)) != 0 || got.MaxAmount.Cmp(new(big.Int).Sub(new(big.Int).Exp(big.NewInt(10), big.NewInt(78), nil), big.NewInt(1))) != 0 {
		t.Fatalf("refund policy must allow partial amounts while the purchase lock enforces remaining amount: %+v", got)
	}
}

func TestRefundResponseIncludesGrossFeeAndMerchantNetAmounts(t *testing.T) {
	got := refundResponse(transfers.Transfer{
		ID: "refund-1", Amount: "6000", FeeAmount: "160", MerchantNetAmount: "5840",
		Currency: "YER", Status: transfers.StatusApplied,
	}, "purchase-1")
	body, ok := got["refund"].(map[string]any)
	if !ok || body["gross_amount"] != "6000" || body["fee_amount"] != "160" || body["merchant_net_amount"] != "5840" {
		t.Fatalf("refund response must expose exact gross, fee, and merchant-net amounts: %#v", got)
	}
}

func TestRefundSourceLegsOmitZeroMerchantNet(t *testing.T) {
	legs := refundSourceLegs("bln-merchant", "bln-fees", big.NewInt(0), big.NewInt(9999))
	if len(legs) != 1 || legs[0].BalanceID != "bln-fees" || legs[0].PreciseAmount.Cmp(big.NewInt(9999)) != 0 {
		t.Fatalf("fee-only refund must contain only its positive source leg: %+v", legs)
	}
	if len(refundSourceLegs("bln-merchant", "bln-fees", big.NewInt(5840), big.NewInt(160))) != 2 {
		t.Fatal("ordinary fee refunds must retain both positive source legs")
	}
}
