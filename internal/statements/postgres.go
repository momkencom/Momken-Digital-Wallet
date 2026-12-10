package statements

import (
	"context"
	"errors"
	"math/big"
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

func (s *PostgresStore) EnrichLedgerEntries(ctx context.Context, balanceID string, entries []Entry) ([]Entry, error) {
	if s == nil || s.pool == nil || balanceID == "" {
		return nil, errors.New("invalid ledger posting enrichment request")
	}
	parentIDs := make([]string, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.LedgerParentTransactionID == "" {
			continue
		}
		if _, exists := seen[entry.LedgerParentTransactionID]; exists {
			continue
		}
		seen[entry.LedgerParentTransactionID] = struct{}{}
		parentIDs = append(parentIDs, entry.LedgerParentTransactionID)
	}
	if len(parentIDs) == 0 {
		return entries, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT 'purchase'::text,id,blnk_transaction_id,source_balance_id,destination_balance_id,
		precise_amount::text,fee_amount::text,merchant_net_amount::text,fee_balance_id
		FROM wallet_purchases
		WHERE blnk_transaction_id=ANY($1::text[]) AND status='applied'
		  AND (source_balance_id=$2 OR destination_balance_id=$2 OR fee_balance_id=$2)
		UNION ALL
		SELECT 'refund'::text,id,blnk_transaction_id,source_balance_id,destination_balance_id,
		precise_amount::text,fee_amount::text,merchant_net_amount::text,fee_balance_id
		FROM wallet_purchase_refunds
		WHERE blnk_transaction_id=ANY($1::text[]) AND status='applied'
		  AND (source_balance_id=$2 OR destination_balance_id=$2 OR fee_balance_id=$2)`, parentIDs, balanceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type posting struct {
		kind, id, parentID, sourceID, destinationID, gross, fee, merchantNet, feeBalanceID string
	}
	postings := make(map[string]posting)
	for rows.Next() {
		var item posting
		if err := rows.Scan(&item.kind, &item.id, &item.parentID, &item.sourceID, &item.destinationID, &item.gross, &item.fee, &item.merchantNet, &item.feeBalanceID); err != nil {
			return nil, err
		}
		if item.parentID == "" || item.id == "" {
			return nil, errors.New("application posting has incomplete Blnk linkage")
		}
		if _, duplicate := postings[item.parentID]; duplicate {
			return nil, errors.New("multiple application postings share one Blnk parent transaction")
		}
		gross, grossOK := new(big.Int).SetString(item.gross, 10)
		fee, feeOK := new(big.Int).SetString(item.fee, 10)
		net, netOK := new(big.Int).SetString(item.merchantNet, 10)
		if !grossOK || !feeOK || !netOK || gross.Sign() <= 0 || fee.Sign() < 0 || net.Sign() <= 0 ||
			new(big.Int).Add(new(big.Int).Set(fee), net).Cmp(gross) != 0 {
			return nil, errors.New("application posting has invalid fee allocation")
		}
		postings[item.parentID] = item
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range entries {
		item, ok := postings[entries[i].LedgerParentTransactionID]
		if !ok {
			continue
		}
		var expectedDirection, amount, counterparty string
		switch balanceID {
		case item.sourceID:
			expectedDirection = "debit"
			counterparty = item.destinationID
			amount = item.gross
			if item.kind == "refund" {
				amount = item.merchantNet
			}
		case item.destinationID:
			expectedDirection = "credit"
			counterparty = item.sourceID
			amount = item.merchantNet
			if item.kind == "refund" {
				amount = item.gross
			}
		case item.feeBalanceID:
			if item.feeBalanceID == "" {
				continue
			}
			expectedDirection = "credit"
			counterparty = item.sourceID
			amount = item.fee
			if item.kind == "refund" {
				expectedDirection = "debit"
				counterparty = item.destinationID
			}
		default:
			return nil, errors.New("ledger posting does not belong to the requested wallet balance")
		}
		if entries[i].Direction != expectedDirection {
			return nil, errors.New("Blnk statement direction disagrees with the application posting")
		}
		entries[i].ID = item.id
		entries[i].Amount = amount
		entries[i].GrossAmount = item.gross
		entries[i].FeeAmount = item.fee
		entries[i].CounterpartyBalanceID = counterparty
	}
	return entries, nil
}

func (s *PostgresStore) ListEntries(ctx context.Context, actor, wallet string, limit, offset int, from, to time.Time) ([]Entry, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,direction,precise_amount,gross_amount,fee_amount,amount_precision,currency,description,counterparty_name,counterparty_account_number_masked,status,created_at FROM (
		SELECT t.id,'debit'::text AS direction,t.precise_amount::text AS precise_amount,t.precise_amount::text AS gross_amount,'0'::text AS fee_amount,t.amount_precision::int,t.currency,t.description,
			COALESCE(NULLIF(u.display_name,''),'Momken customer') AS counterparty_name,
			CASE WHEN length(u.account_number)>=4 THEN '••••••••' || right(u.account_number,4) ELSE '' END AS counterparty_account_number_masked,
			t.status,t.created_at
		FROM wallet_transfers t
		JOIN wallets sw ON sw.id=t.source_wallet_id AND sw.owner_user_id=$1
		JOIN wallets dw ON dw.id=t.destination_wallet_id
		JOIN wallet_users u ON u.id=dw.owner_user_id
		WHERE t.actor_id=$1 AND t.source_wallet_id=$2 AND t.status='applied'
		UNION ALL
		SELECT t.id,'credit'::text,t.precise_amount::text,t.precise_amount::text,'0'::text,t.amount_precision::int,t.currency,t.description,
			COALESCE(NULLIF(u.display_name,''),'Momken customer'),
			CASE WHEN length(u.account_number)>=4 THEN '••••••••' || right(u.account_number,4) ELSE '' END,
			t.status,t.created_at
		FROM wallet_transfers t
		JOIN wallets dw ON dw.id=t.destination_wallet_id AND dw.owner_user_id=$1
		JOIN wallets sw ON sw.id=t.source_wallet_id
		JOIN wallet_users u ON u.id=sw.owner_user_id
		WHERE t.destination_wallet_id=$2 AND t.status='applied'
		UNION ALL
		SELECT p.id,'debit'::text,p.precise_amount::text,p.precise_amount::text,p.fee_amount::text,p.amount_precision::int,p.currency,p.description,
			COALESCE(NULLIF(m.business_name,''),NULLIF(u.display_name,''),'Merchant'),
			''::text,p.status,p.created_at
		FROM wallet_purchases p
		JOIN wallets sw ON sw.id=p.source_wallet_id AND sw.owner_user_id=$1
		JOIN wallet_users u ON u.id=p.merchant_user_id
		LEFT JOIN wallet_merchants m ON m.user_id=p.merchant_user_id
		WHERE p.actor_user_id=$1 AND p.source_wallet_id=$2 AND p.status='applied'
		UNION ALL
		SELECT p.id,'credit'::text,p.merchant_net_amount::text,p.precise_amount::text,p.fee_amount::text,p.amount_precision::int,p.currency,p.description,
			COALESCE(NULLIF(u.display_name,''),'Momken customer'),
			CASE WHEN length(u.account_number)>=4 THEN '••••••••' || right(u.account_number,4) ELSE '' END,
			p.status,p.created_at
		FROM wallet_purchases p
		JOIN wallets dw ON dw.id=$2 AND dw.owner_user_id=$1 AND dw.blnk_balance_id=p.destination_balance_id
		JOIN wallet_users u ON u.id=p.actor_user_id
		WHERE p.merchant_user_id=$1 AND p.status='applied'
		UNION ALL
		SELECT f.id,'credit'::text,f.precise_amount::text,f.precise_amount::text,'0'::text,f.amount_precision::int,f.currency,
			'Synthetic funding'::text,'Momken funding'::text,''::text,f.status,f.created_at
		FROM wallet_synthetic_fundings f
		JOIN wallets w ON w.id=f.wallet_id AND w.owner_user_id=$1
		WHERE f.actor_user_id=$1 AND f.wallet_id=$2 AND f.status='applied'
		UNION ALL
		SELECT r.id,'credit'::text,r.precise_amount::text,r.precise_amount::text,r.fee_amount::text,r.amount_precision::int,r.currency,r.description,
			COALESCE(NULLIF(m.business_name,''),NULLIF(u.display_name,''),'Merchant'),
			CASE WHEN length(u.account_number)>=4 THEN '••••••••' || right(u.account_number,4) ELSE '' END,
			r.status,r.created_at
		FROM wallet_purchase_refunds r
		JOIN wallets cw ON cw.id=r.destination_wallet_id AND cw.owner_user_id=$1
		JOIN wallet_users u ON u.id=r.actor_user_id
		LEFT JOIN wallet_merchants m ON m.user_id=r.actor_user_id
		WHERE r.destination_wallet_id=$2 AND r.status='applied'
		UNION ALL
		SELECT r.id,'debit'::text,r.merchant_net_amount::text,r.precise_amount::text,r.fee_amount::text,r.amount_precision::int,r.currency,r.description,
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
		if err := rows.Scan(&e.ID, &e.Direction, &e.Amount, &e.GrossAmount, &e.FeeAmount, &e.Precision, &e.Currency, &e.Description, &e.CounterpartyName, &e.CounterpartyAccountNumberMasked, &e.Status, &e.CreatedAt); err != nil {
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
	rows, err := s.pool.Query(ctx, `SELECT id,direction,precise_amount,gross_amount,fee_amount,amount_precision,currency,description,status,created_at FROM (
		SELECT id,'debit'::text AS direction,precise_amount::text AS precise_amount,precise_amount::text AS gross_amount,'0'::text AS fee_amount,amount_precision::int,currency,description,status,created_at
		FROM wallet_transfers WHERE source_wallet_id=$1 AND status='applied'
		UNION ALL
		SELECT id,'credit'::text,precise_amount::text,precise_amount::text,'0'::text,amount_precision::int,currency,description,status,created_at
		FROM wallet_transfers WHERE destination_wallet_id=$1 AND status='applied'
		UNION ALL
		SELECT p.id,'debit'::text,p.precise_amount::text,p.precise_amount::text,p.fee_amount::text,p.amount_precision::int,p.currency,p.description,p.status,p.created_at
		FROM wallet_purchases p WHERE p.source_wallet_id=$1 AND p.status='applied'
		UNION ALL
		SELECT p.id,'credit'::text,p.merchant_net_amount::text,p.precise_amount::text,p.fee_amount::text,p.amount_precision::int,p.currency,p.description,p.status,p.created_at
		FROM wallet_purchases p
		JOIN wallets w ON w.id=$1 AND w.blnk_balance_id=p.destination_balance_id
		WHERE p.status='applied'
		UNION ALL
		SELECT f.id,'credit'::text,f.precise_amount::text,f.precise_amount::text,'0'::text,f.amount_precision::int,f.currency,
			'Synthetic funding'::text,f.status,f.created_at
		FROM wallet_synthetic_fundings f WHERE f.wallet_id=$1 AND f.status='applied'
		UNION ALL
		SELECT r.id,'debit'::text,r.merchant_net_amount::text,r.precise_amount::text,r.fee_amount::text,r.amount_precision::int,r.currency,r.description,r.status,r.created_at
		FROM wallet_purchase_refunds r WHERE r.source_wallet_id=$1 AND r.status='applied'
		UNION ALL
		SELECT r.id,'credit'::text,r.precise_amount::text,r.precise_amount::text,r.fee_amount::text,r.amount_precision::int,r.currency,r.description,r.status,r.created_at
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
		if err := rows.Scan(&entry.ID, &entry.Direction, &entry.Amount, &entry.GrossAmount, &entry.FeeAmount, &entry.Precision, &entry.Currency, &entry.Description, &entry.Status, &entry.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, entry)
	}
	return result, rows.Err()
}
