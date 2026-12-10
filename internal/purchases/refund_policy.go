package purchases

import (
	"context"
	"errors"
	"math/big"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/transfers"
)

var ErrRefundLimitExceeded = errors.New("refund amount exceeds the remaining refundable purchase amount")
var ErrRefundPolicyMismatch = errors.New("refund currency precision differs from the original purchase")

type RefundPolicyProvider struct {
	base transfers.PolicyProvider
}

func NewRefundPolicyProvider(base transfers.PolicyProvider) *RefundPolicyProvider {
	return &RefundPolicyProvider{base: base}
}

func (p *RefundPolicyProvider) ActivePolicy(ctx context.Context, currency string) (transfers.Policy, error) {
	if p == nil || p.base == nil {
		return transfers.Policy{}, transfers.ErrInvalidTransfer
	}
	policy, err := p.base.ActivePolicy(ctx, currency)
	if err != nil {
		return transfers.Policy{}, err
	}
	if policy.Currency != currency || policy.Precision <= 0 || policy.Version <= 0 || policy.RoundingMode != "reject" {
		return transfers.Policy{}, transfers.ErrInvalidTransfer
	}
	policy.MinAmount = big.NewInt(1)
	policy.MaxAmount = new(big.Int).Sub(new(big.Int).Exp(big.NewInt(10), big.NewInt(78), nil), big.NewInt(1))
	return policy, nil
}

func validateRefundAmount(original, reserved, requested *big.Int) error {
	if original == nil || reserved == nil || requested == nil ||
		original.Sign() <= 0 || reserved.Sign() < 0 || requested.Sign() <= 0 {
		return ErrRefundLimitExceeded
	}
	remaining := new(big.Int).Sub(new(big.Int).Set(original), reserved)
	if remaining.Sign() <= 0 || requested.Cmp(remaining) > 0 {
		return ErrRefundLimitExceeded
	}
	return nil
}

func calculateRefundAllocation(originalGross, originalFee, alreadyRefundedGross, alreadyRefundedFee, requested *big.Int) (*big.Int, *big.Int, error) {
	if originalGross == nil || originalFee == nil || alreadyRefundedGross == nil || alreadyRefundedFee == nil || requested == nil ||
		originalGross.Sign() <= 0 || originalFee.Sign() < 0 || originalFee.Cmp(originalGross) >= 0 ||
		alreadyRefundedGross.Sign() < 0 || alreadyRefundedGross.Cmp(originalGross) > 0 ||
		alreadyRefundedFee.Sign() < 0 || alreadyRefundedFee.Cmp(originalFee) > 0 ||
		requested.Sign() <= 0 {
		return nil, nil, ErrRefundLimitExceeded
	}
	remainingGross := new(big.Int).Sub(new(big.Int).Set(originalGross), alreadyRefundedGross)
	if requested.Cmp(remainingGross) > 0 {
		return nil, nil, ErrRefundLimitExceeded
	}
	remainingFee := new(big.Int).Sub(new(big.Int).Set(originalFee), alreadyRefundedFee)
	var feeRefund *big.Int
	if requested.Cmp(remainingGross) == 0 {
		feeRefund = remainingFee
	} else {
		cumulativeGross := new(big.Int).Add(new(big.Int).Set(alreadyRefundedGross), requested)
		cumulativeFee := new(big.Int).Mul(cumulativeGross, originalFee)
		cumulativeFee.Quo(cumulativeFee, originalGross)
		feeRefund = new(big.Int).Sub(cumulativeFee, alreadyRefundedFee)
	}
	if feeRefund.Sign() < 0 || feeRefund.Cmp(requested) >= 0 {
		return nil, nil, ErrRefundLimitExceeded
	}
	merchantNet := new(big.Int).Sub(new(big.Int).Set(requested), feeRefund)
	return feeRefund, merchantNet, nil
}
