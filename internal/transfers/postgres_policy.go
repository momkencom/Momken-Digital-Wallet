package transfers

import (
	"context"
	"math/big"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresPolicyProvider struct{ pool *pgxpool.Pool }

func NewPostgresPolicyProvider(pool *pgxpool.Pool) *PostgresPolicyProvider {
	return &PostgresPolicyProvider{pool: pool}
}

func (p *PostgresPolicyProvider) ActivePolicy(ctx context.Context, currency string) (Policy, error) {
	var policy Policy
	var minAmount, maxAmount string
	err := p.pool.QueryRow(ctx, `SELECT version,currency,precision,min_amount::text,max_amount::text,rounding_mode
        FROM wallet_currency_policies
        WHERE currency=$1 AND status='approved' AND effective_from <= now()
          AND (effective_to IS NULL OR effective_to > now())
        ORDER BY version DESC LIMIT 1`, currency).Scan(
		&policy.Version, &policy.Currency, &policy.Precision, &minAmount, &maxAmount, &policy.RoundingMode)
	if err != nil {
		return Policy{}, err
	}
	policy.MinAmount, _ = new(big.Int).SetString(minAmount, 10)
	policy.MaxAmount, _ = new(big.Int).SetString(maxAmount, 10)
	if policy.MinAmount == nil || policy.MaxAmount == nil {
		return Policy{}, pgx.ErrNoRows
	}
	return policy, nil
}
