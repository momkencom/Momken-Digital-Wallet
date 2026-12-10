package fees

import (
	"errors"
	"math/big"
	"testing"
)

func amount(v string) *big.Int {
	n, ok := new(big.Int).SetString(v, 10)
	if !ok {
		panic("invalid test amount")
	}
	return n
}

func TestCalculateMerchantCommissionUsesExactMinorUnitsAndFloorRounding(t *testing.T) {
	policy := Policy{
		Version: 4, Currency: "YER", Enabled: true, RateBPS: 275,
		FixedAmount: "10", MinAmount: "0", MaxAmount: "0",
		RoundingMode: RoundingFloor, PlatformBalanceID: "bln-platform-fees",
	}
	quote, err := Calculate(amount("10003"), "YER", policy)
	if err != nil {
		t.Fatal(err)
	}
	if quote.FeeAmount.String() != "285" || quote.MerchantNetAmount.String() != "9718" ||
		quote.GrossAmount.String() != "10003" || quote.PolicyVersion != 4 {
		t.Fatalf("unexpected exact fee allocation: %+v", quote)
	}
}

func TestCalculateMerchantCommissionAppliesConfiguredMinimumAndMaximum(t *testing.T) {
	policy := Policy{
		Version: 1, Currency: "SAR", Enabled: true, RateBPS: 100,
		FixedAmount: "0", MinAmount: "25", MaxAmount: "60",
		RoundingMode: RoundingFloor, PlatformBalanceID: "bln-fees-sar",
	}
	minimum, err := Calculate(amount("1000"), "SAR", policy)
	if err != nil || minimum.FeeAmount.String() != "25" {
		t.Fatalf("minimum fee should be applied: quote=%+v err=%v", minimum, err)
	}
	maximum, err := Calculate(amount("10000"), "SAR", policy)
	if err != nil || maximum.FeeAmount.String() != "60" {
		t.Fatalf("maximum fee should be applied: quote=%+v err=%v", maximum, err)
	}
}

func TestCalculateDisabledFeeLeavesGrossAmountWithMerchant(t *testing.T) {
	quote, err := Calculate(amount("5000"), "USD", Policy{Version: 2, Currency: "USD", Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	if quote.FeeAmount.Sign() != 0 || quote.MerchantNetAmount.String() != "5000" {
		t.Fatalf("disabled policy must not reduce merchant proceeds: %+v", quote)
	}
}

func TestCalculateRejectsFeeThatConsumesGrossAmount(t *testing.T) {
	policy := Policy{
		Version: 1, Currency: "YER", Enabled: true, RateBPS: 10000,
		FixedAmount: "0", MinAmount: "0", MaxAmount: "0",
		RoundingMode: RoundingFloor, PlatformBalanceID: "bln-fees",
	}
	_, err := Calculate(amount("100"), "YER", policy)
	if !errors.Is(err, ErrInvalidFeePolicy) {
		t.Fatalf("fee equal to gross must be rejected, got %v", err)
	}
}

func TestCalculateRejectsInvalidPolicyAndCurrency(t *testing.T) {
	base := Policy{
		Version: 1, Currency: "YER", Enabled: true, RateBPS: 100,
		FixedAmount: "0", MinAmount: "0", MaxAmount: "0",
		RoundingMode: RoundingFloor, PlatformBalanceID: "bln-fees",
	}
	tests := []struct {
		name     string
		currency string
		mutate   func(*Policy)
	}{
		{"currency mismatch", "SAR", func(*Policy) {}},
		{"unsupported rounding", "YER", func(p *Policy) { p.RoundingMode = "half_even" }},
		{"rate above 100 percent", "YER", func(p *Policy) { p.RateBPS = 10001 }},
		{"missing platform balance", "YER", func(p *Policy) { p.PlatformBalanceID = "" }},
		{"negative fixed fee", "YER", func(p *Policy) { p.FixedAmount = "-1" }},
		{"minimum above maximum", "YER", func(p *Policy) { p.MinAmount = "10"; p.MaxAmount = "5" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			policy := base
			tc.mutate(&policy)
			if _, err := Calculate(amount("1000"), tc.currency, policy); !errors.Is(err, ErrInvalidFeePolicy) {
				t.Fatalf("expected invalid fee policy, got %v", err)
			}
		})
	}
}
