package purchases

import (
	"context"
	"errors"
	"strings"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/transfers"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }

// LockTransfer serializes ledger side effects for a merchant purchase across
// API instances, using a distinct advisory-lock namespace from wallet transfers.
func (s *PostgresStore) LockTransfer(ctx context.Context, id string) (func(), error) {
	conn, err := pgx.ConnectConfig(ctx, s.pool.Config().ConnConfig.Copy())
	if err != nil {
		return nil, err
	}
	const lockKey = "momken-wallet-purchase:"
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended($1, 0))`, lockKey+id); err != nil {
		_ = conn.Close(context.Background())
		return nil, err
	}
	return func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtextextended($1, 0))`, lockKey+id)
		_ = conn.Close(context.Background())
	}, nil
}
func (s *PostgresStore) Reserve(ctx context.Context, in transfers.Transfer) (transfers.Transfer, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return transfers.Transfer{}, false, err
	}
	defer tx.Rollback(ctx)
	existing, err := scanPurchase(tx.QueryRow(ctx, `SELECT id,actor_user_id,idempotency_key,request_fingerprint,reference,source_wallet_id,point_number,source_balance_id,destination_balance_id,precise_amount::text,amount_precision,currency_policy_version,currency,description,status,COALESCE(blnk_transaction_id,''),created_at,fee_amount::text,merchant_net_amount::text,COALESCE(fee_policy_version,0),fee_balance_id FROM wallet_purchases WHERE actor_user_id=$1 AND idempotency_key=$2`, in.ActorID, in.IdempotencyKey))
	if err == nil {
		if err = tx.Commit(ctx); err != nil {
			return transfers.Transfer{}, false, err
		}
		return existing, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return transfers.Transfer{}, false, err
	}
	var pointID, merchantID string
	err = tx.QueryRow(ctx, `SELECT p.id,p.merchant_user_id FROM wallet_merchant_points p JOIN wallet_merchants m ON m.user_id=p.merchant_user_id JOIN wallet_users mu ON mu.id=m.user_id JOIN wallets sw ON sw.id=$2 JOIN wallet_users su ON su.id=sw.owner_user_id JOIN wallets mw ON mw.owner_user_id=m.user_id AND mw.currency=$4 WHERE p.point_number=$1 AND p.status='active' AND m.status='active' AND mu.role='merchant' AND mu.status='active' AND sw.owner_user_id=$3 AND su.role='customer' AND su.status='active' AND sw.currency=$4 AND sw.status='active' AND sw.provisioning_state='ready' AND sw.blnk_balance_id=$5 AND mw.status='active' AND mw.provisioning_state='ready' AND mw.blnk_balance_id=$6 FOR SHARE OF p,m,sw,mw,mu,su`, in.DestinationWalletID, in.SourceWalletID, in.ActorID, in.Currency, in.SourceBalanceID, in.DestinationBalanceID).Scan(&pointID, &merchantID)
	if err != nil {
		return transfers.Transfer{}, false, transfers.ErrUnauthorized
	}
	tag, err := tx.Exec(ctx, `INSERT INTO wallet_purchases(id,actor_user_id,idempotency_key,request_fingerprint,reference,source_wallet_id,merchant_user_id,merchant_point_id,point_number,source_balance_id,destination_balance_id,precise_amount,amount_precision,currency_policy_version,currency,description,status,fee_amount,merchant_net_amount,fee_policy_version,fee_balance_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,NULLIF($20,0),$21) ON CONFLICT(actor_user_id,idempotency_key) DO NOTHING`, in.ID, in.ActorID, in.IdempotencyKey, in.RequestFingerprint, in.Reference, in.SourceWalletID, merchantID, pointID, in.DestinationWalletID, in.SourceBalanceID, in.DestinationBalanceID, in.Amount, in.Precision, in.CurrencyPolicyVersion, in.Currency, in.Description, in.Status, defaultFeeAmount(in), defaultMerchantNetAmount(in), in.FeePolicyVersion, in.FeeBalanceID)
	if err != nil {
		return transfers.Transfer{}, false, err
	}
	created := tag.RowsAffected() == 1
	out, err := scanPurchase(tx.QueryRow(ctx, `SELECT id,actor_user_id,idempotency_key,request_fingerprint,reference,source_wallet_id,point_number,source_balance_id,destination_balance_id,precise_amount::text,amount_precision,currency_policy_version,currency,description,status,COALESCE(blnk_transaction_id,''),created_at,fee_amount::text,merchant_net_amount::text,COALESCE(fee_policy_version,0),fee_balance_id FROM wallet_purchases WHERE actor_user_id=$1 AND idempotency_key=$2`, in.ActorID, in.IdempotencyKey))
	if err != nil {
		return transfers.Transfer{}, false, err
	}
	if created {
		if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id) VALUES($1,'merchant.purchase.initiated','wallet_purchase',$2,$2)`, out.ActorID, out.ID); err != nil {
			return transfers.Transfer{}, false, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return transfers.Transfer{}, false, err
	}
	return out, created, nil
}

func defaultFeeAmount(in transfers.Transfer) string {
	if in.FeeAmount == "" {
		return "0"
	}
	return in.FeeAmount
}
func defaultMerchantNetAmount(in transfers.Transfer) string {
	if in.MerchantNetAmount == "" {
		return in.Amount
	}
	return in.MerchantNetAmount
}

func scanPurchase(row pgx.Row) (transfers.Transfer, error) {
	var t transfers.Transfer
	err := row.Scan(&t.ID, &t.ActorID, &t.IdempotencyKey, &t.RequestFingerprint, &t.Reference, &t.SourceWalletID, &t.DestinationWalletID, &t.SourceBalanceID, &t.DestinationBalanceID, &t.Amount, &t.Precision, &t.CurrencyPolicyVersion, &t.Currency, &t.Description, &t.Status, &t.BlnkTransactionID, &t.CreatedAt, &t.FeeAmount, &t.MerchantNetAmount, &t.FeePolicyVersion, &t.FeeBalanceID)
	return t, err
}
func (s *PostgresStore) Update(ctx context.Context, id, status, txnID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var actor, previous string
	if err = tx.QueryRow(ctx, `SELECT actor_user_id,status FROM wallet_purchases WHERE id=$1 FOR UPDATE`, id).Scan(&actor, &previous); err != nil {
		return err
	}
	if !transfers.ValidStatusTransition(previous, status) {
		return transfers.ErrInvalidStatusTransition
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_purchases SET status=$2,blnk_transaction_id=COALESCE(NULLIF($3,''),blnk_transaction_id),updated_at=now() WHERE id=$1`, id, status, txnID); err != nil {
		return err
	}
	if previous != status {
		if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id) VALUES($1,$2,'wallet_purchase',$3,$3)`, actor, "merchant.purchase."+status, id); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

type PostgresAuthorizer struct{ pool *pgxpool.Pool }

func NewPostgresAuthorizer(pool *pgxpool.Pool) *PostgresAuthorizer {
	return &PostgresAuthorizer{pool: pool}
}
func (a *PostgresAuthorizer) ResolveBalances(ctx context.Context, actor, sourceWallet, pointNumber, currency string) (string, string, error) {
	if a == nil || a.pool == nil || strings.TrimSpace(actor) == "" || len(pointNumber) < 6 || len(pointNumber) > 12 {
		return "", "", errors.New("invalid purchase destination")
	}
	var source, destination string
	err := a.pool.QueryRow(ctx, `SELECT sw.blnk_balance_id,mw.blnk_balance_id FROM wallets sw JOIN wallet_users su ON su.id=sw.owner_user_id JOIN wallet_merchant_points p ON p.point_number=$3 AND p.status='active' JOIN wallet_merchants m ON m.user_id=p.merchant_user_id AND m.status='active' JOIN wallet_users mu ON mu.id=m.user_id AND mu.role='merchant' AND mu.status='active' JOIN wallets mw ON mw.owner_user_id=m.user_id AND mw.currency=$4 AND mw.status='active' AND mw.provisioning_state='ready' AND mw.blnk_balance_id IS NOT NULL WHERE sw.id=$1 AND sw.owner_user_id=$2 AND su.role='customer' AND su.status='active' AND sw.currency=$4 AND sw.status='active' AND sw.provisioning_state='ready' AND sw.blnk_balance_id IS NOT NULL`, sourceWallet, actor, pointNumber, currency).Scan(&source, &destination)
	if err != nil || source == "" || destination == "" || source == destination {
		return "", "", errors.New("wallet or merchant point unavailable")
	}
	return source, destination, nil
}

var _ transfers.Store = (*PostgresStore)(nil)
var _ transfers.Authorizer = (*PostgresAuthorizer)(nil)

func (s *PostgresStore) ListReconciliation(ctx context.Context, limit int) ([]transfers.Transfer, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("invalid purchase reconciliation limit")
	}
	rows, err := s.pool.Query(ctx, `SELECT id,actor_user_id,idempotency_key,request_fingerprint,reference,source_wallet_id,point_number,source_balance_id,destination_balance_id,precise_amount::text,amount_precision,currency_policy_version,currency,description,status,COALESCE(blnk_transaction_id,''),created_at,fee_amount::text,merchant_net_amount::text,COALESCE(fee_policy_version,0),fee_balance_id FROM wallet_purchases WHERE status IN ('initiating','pending','unknown') ORDER BY created_at ASC,id ASC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]transfers.Transfer, 0, limit)
	for rows.Next() {
		item, scanErr := scanPurchase(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
func (s *PostgresStore) GetReconciliation(ctx context.Context, id string) (transfers.Transfer, bool, error) {
	item, err := scanPurchase(s.pool.QueryRow(ctx, `SELECT id,actor_user_id,idempotency_key,request_fingerprint,reference,source_wallet_id,point_number,source_balance_id,destination_balance_id,precise_amount::text,amount_precision,currency_policy_version,currency,description,status,COALESCE(blnk_transaction_id,''),created_at,fee_amount::text,merchant_net_amount::text,COALESCE(fee_policy_version,0),fee_balance_id FROM wallet_purchases WHERE id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return transfers.Transfer{}, false, nil
	}
	if err != nil {
		return transfers.Transfer{}, false, err
	}
	return item, true, nil
}
func (s *PostgresStore) SaveReconciled(ctx context.Context, item transfers.Transfer) error {
	return s.Update(ctx, item.ID, item.Status, item.BlnkTransactionID)
}

var _ transfers.ReconciliationStore = (*PostgresStore)(nil)
