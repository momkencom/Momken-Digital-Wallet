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
