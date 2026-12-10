package fees

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }

const policySelect = `SELECT currency,version,enabled,rate_bps,fixed_amount::text,min_amount::text,max_amount::text,
	rounding_mode,platform_balance_id,status,created_by,COALESCE(approved_by,''),created_at,approved_at,effective_from,effective_to
	FROM wallet_merchant_fee_policies`

func scanPolicy(row pgx.Row) (Policy, error) {
	var p Policy
	err := row.Scan(&p.Currency, &p.Version, &p.Enabled, &p.RateBPS, &p.FixedAmount, &p.MinAmount, &p.MaxAmount,
		&p.RoundingMode, &p.PlatformBalanceID, &p.Status, &p.CreatedBy, &p.ApprovedBy,
		&p.CreatedAt, &p.ApprovedAt, &p.EffectiveFrom, &p.EffectiveTo)
	return p, err
}

func (s *PostgresStore) CreateDraft(ctx context.Context, p Policy) (Policy, error) {
	if s == nil || s.pool == nil {
		return Policy{}, ErrInvalidFeePolicy
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Policy{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, p.Currency); err != nil {
		return Policy{}, err
	}
	if err = tx.QueryRow(ctx, `SELECT COALESCE(MAX(version),0)+1 FROM wallet_merchant_fee_policies WHERE currency=$1`, p.Currency).Scan(&p.Version); err != nil {
		return Policy{}, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO wallet_merchant_fee_policies(
		currency,version,enabled,rate_bps,fixed_amount,min_amount,max_amount,rounding_mode,platform_balance_id,status,created_by
	) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,'draft',$10) RETURNING created_at`,
		p.Currency, p.Version, p.Enabled, p.RateBPS, p.FixedAmount, p.MinAmount, p.MaxAmount, p.RoundingMode, p.PlatformBalanceID, p.CreatedBy).Scan(&p.CreatedAt)
	if err != nil {
		return Policy{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'merchant_fee_policy.draft_created','merchant_fee_policy',$2)`, p.CreatedBy, p.Currency+":"+formatVersion(p.Version)); err != nil {
		return Policy{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Policy{}, err
	}
	p.Status = "draft"
	return p, nil
}

func (s *PostgresStore) List(ctx context.Context, currency string) ([]Policy, error) {
	if s == nil || s.pool == nil {
		return nil, ErrInvalidFeePolicy
	}
	rows, err := s.pool.Query(ctx, policySelect+` WHERE ($1='' OR currency=$1) ORDER BY currency,version DESC`, currency)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Policy, 0)
	for rows.Next() {
		item, scanErr := scanPolicy(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *PostgresStore) Get(ctx context.Context, currency string, version int64) (Policy, error) {
	if s == nil || s.pool == nil {
		return Policy{}, ErrInvalidFeePolicy
	}
	p, err := scanPolicy(s.pool.QueryRow(ctx, policySelect+` WHERE currency=$1 AND version=$2`, currency, version))
	if errors.Is(err, pgx.ErrNoRows) {
		return Policy{}, ErrNotFound
	}
	return p, err
}

func (s *PostgresStore) Approve(ctx context.Context, currency string, version int64, actor string, at time.Time) (Policy, error) {
	if s == nil || s.pool == nil {
		return Policy{}, ErrInvalidFeePolicy
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Policy{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, currency); err != nil {
		return Policy{}, err
	}
	p, err := scanPolicy(tx.QueryRow(ctx, policySelect+` WHERE currency=$1 AND version=$2 FOR UPDATE`, currency, version))
	if errors.Is(err, pgx.ErrNoRows) {
		return Policy{}, ErrNotFound
	}
	if err != nil {
		return Policy{}, err
	}
	if p.Status != "draft" {
		return Policy{}, ErrNotDraft
	}
	if p.CreatedBy == actor {
		return Policy{}, ErrSelfApproval
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_merchant_fee_policies SET status='retired',effective_to=$2
		WHERE currency=$1 AND status='approved'`, currency, at); err != nil {
		return Policy{}, err
	}
	err = tx.QueryRow(ctx, `UPDATE wallet_merchant_fee_policies
		SET status='approved',approved_by=$3,approved_at=$4,effective_from=$4
		WHERE currency=$1 AND version=$2
		RETURNING approved_by,approved_at,effective_from`, currency, version, actor, at).
		Scan(&p.ApprovedBy, &p.ApprovedAt, &p.EffectiveFrom)
	if err != nil {
		return Policy{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'merchant_fee_policy.approved','merchant_fee_policy',$2)`, actor, currency+":"+formatVersion(version)); err != nil {
		return Policy{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Policy{}, err
	}
	p.Status = "approved"
	return p, nil
}

func (s *PostgresStore) ActivePolicy(ctx context.Context, currency string, at time.Time) (Policy, bool, error) {
	if s == nil || s.pool == nil {
		return Policy{}, false, ErrInvalidFeePolicy
	}
	p, err := scanPolicy(s.pool.QueryRow(ctx, policySelect+` WHERE currency=$1 AND status='approved'
		AND effective_from <= $2 AND (effective_to IS NULL OR effective_to > $2)`, currency, at))
	if errors.Is(err, pgx.ErrNoRows) {
		return Policy{}, false, nil
	}
	if err != nil {
		return Policy{}, false, err
	}
	return p, true, nil
}

func formatVersion(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

var _ Store = (*PostgresStore)(nil)
