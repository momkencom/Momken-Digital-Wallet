package statements

import (
	"context"
	"errors"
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

func (s *PostgresStore) ResolveCounterparties(ctx context.Context, balanceIDs []string) (map[string]Counterparty, error) {
	if s == nil || s.pool == nil || len(balanceIDs) > 100 {
		return nil, errors.New("invalid statement counterparty lookup")
	}
	result := make(map[string]Counterparty, len(balanceIDs))
	if len(balanceIDs) == 0 {
		return result, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT w.blnk_balance_id,
		COALESCE(NULLIF(m.business_name,''),NULLIF(u.display_name,''),CASE WHEN u.role='merchant' THEN 'Merchant' ELSE 'Momken customer' END),
		CASE WHEN length(u.account_number)>=4 THEN '••••••••' || right(u.account_number,4) ELSE '' END
		FROM wallets w
		JOIN wallet_users u ON u.id=w.owner_user_id
		LEFT JOIN wallet_merchants m ON m.user_id=u.id
		WHERE w.blnk_balance_id=ANY($1::text[]) AND w.status='active'`, balanceIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var balanceID string
		var counterparty Counterparty
		if err := rows.Scan(&balanceID, &counterparty.Name, &counterparty.MaskedAccountNumber); err != nil {
			return nil, err
		}
		result[balanceID] = counterparty
	}
	return result, rows.Err()
}

func (s *PostgresStore) ListEntries(ctx context.Context, actor, wallet string, limit, offset int, from, to time.Time) ([]Entry, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,direction,precise_amount,amount_precision,currency,description,counterparty_name,counterparty_account_number_masked,status,created_at FROM (
		SELECT t.id,'debit'::text AS direction,t.precise_amount::text,t.amount_precision::int,t.currency,t.description,
			COALESCE(NULLIF(u.display_name,''),'Momken customer') AS counterparty_name,
			CASE WHEN length(u.account_number)>=4 THEN '••••••••' || right(u.account_number,4) ELSE '' END AS counterparty_account_number_masked,
			t.status,t.created_at
		FROM wallet_transfers t
		JOIN wallets sw ON sw.id=t.source_wallet_id AND sw.owner_user_id=$1
		JOIN wallets dw ON dw.id=t.destination_wallet_id
		JOIN wallet_users u ON u.id=dw.owner_user_id
		WHERE t.actor_id=$1 AND t.source_wallet_id=$2 AND t.status='applied'
		UNION ALL
		SELECT t.id,'credit'::text,t.precise_amount::text,t.amount_precision::int,t.currency,t.description,
			COALESCE(NULLIF(u.display_name,''),'Momken customer'),
			CASE WHEN length(u.account_number)>=4 THEN '••••••••' || right(u.account_number,4) ELSE '' END,
			t.status,t.created_at
		FROM wallet_transfers t
		JOIN wallets dw ON dw.id=t.destination_wallet_id AND dw.owner_user_id=$1
		JOIN wallets sw ON sw.id=t.source_wallet_id
		JOIN wallet_users u ON u.id=sw.owner_user_id
		WHERE t.destination_wallet_id=$2 AND t.status='applied'
		UNION ALL
		SELECT p.id,'debit'::text,p.precise_amount::text,p.amount_precision::int,p.currency,p.description,
			COALESCE(NULLIF(m.business_name,''),NULLIF(u.display_name,''),'Merchant'),
			''::text,p.status,p.created_at
		FROM wallet_purchases p
		JOIN wallets sw ON sw.id=p.source_wallet_id AND sw.owner_user_id=$1
		JOIN wallet_users u ON u.id=p.merchant_user_id
		LEFT JOIN wallet_merchants m ON m.user_id=p.merchant_user_id
		WHERE p.actor_user_id=$1 AND p.source_wallet_id=$2 AND p.status='applied'
		UNION ALL
		SELECT p.id,'credit'::text,p.precise_amount::text,p.amount_precision::int,p.currency,p.description,
			COALESCE(NULLIF(u.display_name,''),'Momken customer'),
			CASE WHEN length(u.account_number)>=4 THEN '••••••••' || right(u.account_number,4) ELSE '' END,
			p.status,p.created_at
		FROM wallet_purchases p
		JOIN wallets dw ON dw.id=$2 AND dw.owner_user_id=$1 AND dw.blnk_balance_id=p.destination_balance_id
		JOIN wallet_users u ON u.id=p.actor_user_id
		WHERE p.merchant_user_id=$1 AND p.status='applied'
		UNION ALL
		SELECT f.id,'credit'::text,f.precise_amount::text,f.amount_precision::int,f.currency,
			'Synthetic funding'::text,'Momken funding'::text,''::text,f.status,f.created_at
		FROM wallet_synthetic_fundings f
		JOIN wallets w ON w.id=f.wallet_id AND w.owner_user_id=$1
		WHERE f.actor_user_id=$1 AND f.wallet_id=$2 AND f.status='applied'
		UNION ALL
		SELECT r.id,'credit'::text,r.precise_amount::text,r.amount_precision::int,r.currency,r.description,
			COALESCE(NULLIF(m.business_name,''),NULLIF(u.display_name,''),'Merchant'),
			CASE WHEN length(u.account_number)>=4 THEN '••••••••' || right(u.account_number,4) ELSE '' END,
			r.status,r.created_at
		FROM wallet_purchase_refunds r
		JOIN wallets cw ON cw.id=r.destination_wallet_id AND cw.owner_user_id=$1
		JOIN wallet_users u ON u.id=r.actor_user_id
		LEFT JOIN wallet_merchants m ON m.user_id=r.actor_user_id
		WHERE r.destination_wallet_id=$2 AND r.status='applied'
		UNION ALL
		SELECT r.id,'debit'::text,r.precise_amount::text,r.amount_precision::int,r.currency,r.description,
			COALESCE(NULLIF(u.display_name,''),'Momken customer'),
			CASE WHEN length(u.account_number)>=4 THEN '••••••••' || right(u.account_number,4) ELSE '' END,
			r.status,r.created_at
		FROM wallet_purchase_refunds r
		JOIN wallets mw ON mw.id=r.source_wallet_id AND mw.owner_user_id=$1
		JOIN wallets cw ON cw.id=r.destination_wallet_id
		JOIN wallet_users u ON u.id=cw.owner_user_id
		WHERE r.actor_user_id=$1 AND r.source_wallet_id=$2 AND r.status='applied'
	) movements
	WHERE ($3::timestamptz IS NULL OR created_at >= $3)
	  AND ($4::timestamptz IS NULL OR created_at <= $4)
	ORDER BY created_at DESC,id DESC,direction ASC LIMIT $5 OFFSET $6`,
		actor, wallet, nullableDate(from), nullableDate(to), limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Entry, 0, limit)
	for rows.Next() {
		var e Entry
		if err := rows.Scan(&e.ID, &e.Direction, &e.Amount, &e.Precision, &e.Currency, &e.Description, &e.CounterpartyName, &e.CounterpartyAccountNumberMasked, &e.Status, &e.CreatedAt); err != nil {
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
		SELECT id,'debit'::text AS direction,precise_amount::text,amount_precision::int,currency,description,status,created_at
		FROM wallet_transfers WHERE source_wallet_id=$1 AND status='applied'
		UNION ALL
		SELECT id,'credit'::text,precise_amount::text,amount_precision::int,currency,description,status,created_at
		FROM wallet_transfers WHERE destination_wallet_id=$1 AND status='applied'
		UNION ALL
		SELECT p.id,'debit'::text,p.precise_amount::text,p.amount_precision::int,p.currency,p.description,p.status,p.created_at
		FROM wallet_purchases p WHERE p.source_wallet_id=$1 AND p.status='applied'
		UNION ALL
		SELECT p.id,'credit'::text,p.precise_amount::text,p.amount_precision::int,p.currency,p.description,p.status,p.created_at
		FROM wallet_purchases p
		JOIN wallets w ON w.id=$1 AND w.blnk_balance_id=p.destination_balance_id
		WHERE p.status='applied'
		UNION ALL
		SELECT f.id,'credit'::text,f.precise_amount::text,f.amount_precision::int,f.currency,
			'Synthetic funding'::text,f.status,f.created_at
		FROM wallet_synthetic_fundings f WHERE f.wallet_id=$1 AND f.status='applied'
		UNION ALL
		SELECT r.id,'debit'::text,r.precise_amount::text,r.amount_precision::int,r.currency,r.description,r.status,r.created_at
		FROM wallet_purchase_refunds r WHERE r.source_wallet_id=$1 AND r.status='applied'
		UNION ALL
		SELECT r.id,'credit'::text,r.precise_amount::text,r.amount_precision::int,r.currency,r.description,r.status,r.created_at
		FROM wallet_purchase_refunds r WHERE r.destination_wallet_id=$1 AND r.status='applied'
	) movements
	WHERE ($2::timestamptz IS NULL OR created_at >= $2)
	  AND ($3::timestamptz IS NULL OR created_at <= $3)
	ORDER BY created_at DESC,id DESC,direction ASC LIMIT $4 OFFSET $5`,
		wallet, nullableDate(from), nullableDate(to), limit, offset)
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
