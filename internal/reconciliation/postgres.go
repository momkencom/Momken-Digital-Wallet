package reconciliation

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresSource struct{ pool *pgxpool.Pool }

func NewPostgresSource(pool *pgxpool.Pool) *PostgresSource { return &PostgresSource{pool: pool} }
func (s *PostgresSource) ListApplicationRecords(ctx context.Context, limit int) ([]Record, error) {
	if s == nil || s.pool == nil || limit < 1 || limit > 5000 {
		return nil, errors.New("invalid reconciliation source request")
	}
	rows, err := s.pool.Query(ctx, `SELECT reference,precise_amount,amount_precision,currency,source_balance_id,destination_balance_id,status FROM (
		SELECT reference,precise_amount::text AS precise_amount,amount_precision,currency,source_balance_id,destination_balance_id,status,created_at,id FROM wallet_transfers
		UNION ALL
		SELECT reference,precise_amount::text AS precise_amount,amount_precision,currency,source_balance_id,destination_balance_id,status,created_at,id FROM wallet_synthetic_fundings
		UNION ALL
		SELECT reference,precise_amount::text AS precise_amount,amount_precision,currency,source_balance_id,destination_balance_id,status,created_at,id FROM wallet_purchases
		UNION ALL
		SELECT reference,precise_amount::text AS precise_amount,amount_precision,currency,source_balance_id,destination_balance_id,status,created_at,id FROM wallet_purchase_refunds
	) AS posting_records ORDER BY created_at DESC,id DESC LIMIT $1`, limit+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Record, 0, limit)
	for rows.Next() {
		var v Record
		if err := rows.Scan(&v.Reference, &v.Amount, &v.Precision, &v.Currency, &v.Source, &v.Destination, &v.Status); err != nil {
			return nil, err
		}
		items = append(items, v)
		if len(items) > limit {
			return nil, errors.New("application reconciliation extract exceeded safety limit")
		}
	}
	return items, rows.Err()
}
