package currencypolicies

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"strconv"
	"time"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }
func (s *PostgresStore) CreateDraft(ctx context.Context, p Policy) (Policy, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Policy{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, p.Currency); err != nil {
		return Policy{}, err
	}
	if err = tx.QueryRow(ctx, `SELECT COALESCE(MAX(version),0)+1 FROM wallet_currency_policies WHERE currency=$1`, p.Currency).Scan(&p.Version); err != nil {
		return Policy{}, err
	}
	err = tx.QueryRow(ctx, `INSERT INTO wallet_currency_policies(currency,version,precision,min_amount,max_amount,rounding_mode,status,created_by) VALUES($1,$2,$3,$4,$5,$6,'draft',$7) RETURNING created_at`, p.Currency, p.Version, p.Precision, p.MinAmount, p.MaxAmount, p.RoundingMode, p.CreatedBy).Scan(&p.CreatedAt)
	if err != nil {
		return Policy{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'currency_policy.draft_created','currency_policy',$2)`, p.CreatedBy, p.Currency+":"+itoa(p.Version)); err != nil {
		return Policy{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Policy{}, err
	}
	return p, nil
}
func (s *PostgresStore) List(ctx context.Context, currency string) ([]Policy, error) {
	rows, err := s.pool.Query(ctx, `SELECT currency,version,COALESCE(precision,0),COALESCE(min_amount::text,''),COALESCE(max_amount::text,''),rounding_mode,status,COALESCE(created_by,''),COALESCE(approved_by,''),created_at,approved_at,effective_from,effective_to FROM wallet_currency_policies WHERE ($1='' OR currency=$1) ORDER BY currency,version DESC`, currency)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Policy{}
	for rows.Next() {
		var p Policy
		if err = rows.Scan(&p.Currency, &p.Version, &p.Precision, &p.MinAmount, &p.MaxAmount, &p.RoundingMode, &p.Status, &p.CreatedBy, &p.ApprovedBy, &p.CreatedAt, &p.ApprovedAt, &p.EffectiveFrom, &p.EffectiveTo); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
func (s *PostgresStore) Approve(ctx context.Context, currency string, version int64, actor string, at time.Time) (Policy, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Policy{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, currency); err != nil {
		return Policy{}, err
	}
	var p Policy
	err = tx.QueryRow(ctx, `SELECT currency,version,precision,min_amount::text,max_amount::text,rounding_mode,status,COALESCE(created_by,''),created_at FROM wallet_currency_policies WHERE currency=$1 AND version=$2 FOR UPDATE`, currency, version).Scan(&p.Currency, &p.Version, &p.Precision, &p.MinAmount, &p.MaxAmount, &p.RoundingMode, &p.Status, &p.CreatedBy, &p.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Policy{}, ErrNotFound
	}
	if err != nil {
		return Policy{}, err
	}
	if p.Status != "draft" {
		return Policy{}, ErrNotDraft
	}
	if p.CreatedBy == "" || p.CreatedBy == actor {
		return Policy{}, ErrSelfApproval
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_currency_policies SET status='retired',effective_to=$2 WHERE currency=$1 AND status='approved'`, currency, at); err != nil {
		return Policy{}, err
	}
	err = tx.QueryRow(ctx, `UPDATE wallet_currency_policies SET status='approved',approved_by=$3,approved_at=$4,effective_from=$4 WHERE currency=$1 AND version=$2 RETURNING approved_by,approved_at,effective_from`, currency, version, actor, at).Scan(&p.ApprovedBy, &p.ApprovedAt, &p.EffectiveFrom)
	if err != nil {
		return Policy{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'currency_policy.approved','currency_policy',$2)`, actor, currency+":"+itoa(version)); err != nil {
		return Policy{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Policy{}, err
	}
	p.Status = "approved"
	return p, nil
}
func itoa(v int64) string { return strconv.FormatInt(v, 10) }
