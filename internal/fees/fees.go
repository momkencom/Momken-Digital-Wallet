package fees

import (
	"math/big"
	"strings"
)

const (
	RoundingFloor         = "floor"
	basisPointDenominator = 10000
)

type Quote struct {
	PolicyVersion     int64
	Currency          string
	GrossAmount       *big.Int
	FeeAmount         *big.Int
	MerchantNetAmount *big.Int
	PlatformBalanceID string
}

func Calculate(gross *big.Int, currency string, policy Policy) (Quote, error) {
	if gross == nil || gross.Sign() <= 0 || currency != strings.TrimSpace(currency) ||
		(currency != "YER" && currency != "SAR" && currency != "USD") ||
		policy.Version < 0 || policy.Currency != currency {
		return Quote{}, ErrInvalidFeePolicy
	}
	grossCopy := new(big.Int).Set(gross)
	if !policy.Enabled {
		return Quote{
			PolicyVersion: policy.Version, Currency: currency,
			GrossAmount: grossCopy, FeeAmount: new(big.Int),
			MerchantNetAmount: new(big.Int).Set(grossCopy),
		}, nil
	}
	if policy.Version <= 0 || policy.RateBPS < 0 || policy.RateBPS > basisPointDenominator ||
		!validPolicyInteger(policy.FixedAmount) || !validPolicyInteger(policy.MinAmount) || !validPolicyInteger(policy.MaxAmount) ||
		policy.RoundingMode != RoundingFloor ||
		strings.TrimSpace(policy.PlatformBalanceID) == "" ||
		policy.PlatformBalanceID != strings.TrimSpace(policy.PlatformBalanceID) {
		return Quote{}, ErrInvalidFeePolicy
	}

	fixed, _ := new(big.Int).SetString(policy.FixedAmount, 10)
	minimum, _ := new(big.Int).SetString(policy.MinAmount, 10)
	maximum, _ := new(big.Int).SetString(policy.MaxAmount, 10)
	if maximum.Sign() > 0 && minimum.Cmp(maximum) > 0 {
		return Quote{}, ErrInvalidFeePolicy
	}
	fee := new(big.Int).Mul(grossCopy, big.NewInt(policy.RateBPS))
	fee.Quo(fee, big.NewInt(basisPointDenominator))
	fee.Add(fee, fixed)
	if fee.Cmp(minimum) < 0 {
		fee.Set(minimum)
	}
	if maximum.Sign() > 0 && fee.Cmp(maximum) > 0 {
		fee.Set(maximum)
	}
	if fee.Sign() < 0 || fee.Cmp(grossCopy) >= 0 {
		return Quote{}, ErrInvalidFeePolicy
	}
	net := new(big.Int).Sub(new(big.Int).Set(grossCopy), fee)
	return Quote{
		PolicyVersion: policy.Version, Currency: currency,
		GrossAmount: grossCopy, FeeAmount: new(big.Int).Set(fee),
		MerchantNetAmount: net, PlatformBalanceID: policy.PlatformBalanceID,
	}, nil
}
