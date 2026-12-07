package statements

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }
func (s *PostgresStore) ResolveWallet(ctx context.Context, actor, wallet string) (string, string, error) {
	var balanceID, currency string
	err := s.pool.QueryRow(ctx, `SELECT blnk_balance_id,currency FROM wallets WHERE id=$1 AND owner_user_id=$2 AND status='active' AND provisioning_state='ready' AND blnk_balance_id IS NOT NULL`, wallet, actor).Scan(&balanceID, &currency)
	if err != nil {
		return "", "", err
	}
	return balanceID, currency, nil
}
func (s *PostgresStore) ListWalletsForOwner(ctx context.Context, actor string) ([]WalletReference, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,currency,blnk_balance_id
		FROM wallets
		WHERE owner_user_id=$1 AND status='active' AND provisioning_state='ready' AND blnk_balance_id IS NOT NULL
		ORDER BY CASE currency WHEN 'YER' THEN 1 WHEN 'SAR' THEN 2 WHEN 'USD' THEN 3 ELSE 4 END,id`, actor)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]WalletReference, 0, 3)
	for rows.Next() {
		var item WalletReference
		if err := rows.Scan(&item.ID, &item.Currency, &item.BalanceID); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *PostgresStore) ListEntries(ctx context.Context, actor, wallet string, limit, offset int, from, to time.Time) ([]Entry, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,direction,precise_amount,amount_precision,currency,description,status,created_at FROM (
 SELECT id,'debit'::text AS direction,precise_amount::text AS precise_amount,amount_precision::int AS amount_precision,currency,description,status,created_at FROM wallet_transfers WHERE actor_id=$1 AND source_wallet_id=$2 AND status='applied'
 UNION ALL
 SELECT id,'credit'::text AS direction,precise_amount::text AS precise_amount,amount_precision::int AS amount_precision,currency,description,status,created_at FROM wallet_transfers WHERE destination_wallet_id=$2 AND status='applied' AND destination_wallet_id IN (SELECT id FROM wallets WHERE id=$2 AND owner_user_id=$1)
 ) movements WHERE ($3::timestamptz IS NULL OR created_at >= $3) AND ($4::timestamptz IS NULL OR created_at <= $4) ORDER BY created_at DESC,id DESC,direction ASC LIMIT $5 OFFSET $6`, actor, wallet, nullableDate(from), nullableDate(to), limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Entry, 0, limit)
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.Direction, &e.Amount, &e.Precision, &e.Currency, &e.Description, &e.Status, &e.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}
func nullableDate(v time.Time) any {
	if v.IsZero() {
		return nil
	}
	return v
}

// ResolveWalletForAdmin is intentionally exposed only through the admin-only
// statement handler. It never returns the ledger balance ID to the caller.
func (s *PostgresStore) ResolveWalletForAdmin(ctx context.Context, wallet string) (string, string, error) {
	var balanceID, currency string
	err := s.pool.QueryRow(ctx, `SELECT blnk_balance_id,currency FROM wallets WHERE id=$1 AND status='active' AND provisioning_state='ready' AND blnk_balance_id IS NOT NULL`, wallet).Scan(&balanceID, &currency)
	if err != nil {
		return "", "", err
	}
	return balanceID, currency, nil
}

func (s *PostgresStore) ListAdminEntries(ctx context.Context, wallet string, limit, offset int, from, to time.Time) ([]Entry, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,direction,precise_amount,amount_precision,currency,description,status,created_at FROM (
 SELECT id,'debit'::text AS direction,precise_amount::text AS precise_amount,amount_precision::int AS amount_precision,currency,description,status,created_at FROM wallet_transfers WHERE source_wallet_id=$1 AND status='applied'
 UNION ALL
 SELECT id,'credit'::text AS direction,precise_amount::text AS precise_amount,amount_precision::int AS amount_precision,currency,description,status,created_at FROM wallet_transfers WHERE destination_wallet_id=$1 AND status='applied'
 ) movements WHERE ($2::timestamptz IS NULL OR created_at >= $2) AND ($3::timestamptz IS NULL OR created_at <= $3) ORDER BY created_at DESC,id DESC,direction ASC LIMIT $4 OFFSET $5`, wallet, nullableDate(from), nullableDate(to), limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Entry, 0, limit)
	for rows.Next() {
		var entry Entry
		if err := rows.Scan(&entry.ID, &entry.Direction, &entry.Amount, &entry.Precision, &entry.Currency, &entry.Description, &entry.Status, &entry.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, entry)
	}
	return result, rows.Err()
}
