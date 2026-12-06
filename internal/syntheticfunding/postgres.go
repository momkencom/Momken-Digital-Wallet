package syntheticfunding

import (
	"context"
	"errors"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }
func (s *PostgresStore) Reserve(ctx context.Context, in Funding) (Funding, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Funding{}, false, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `INSERT INTO wallet_synthetic_fundings(id,actor_user_id,idempotency_key,request_fingerprint,reference,wallet_id,source_balance_id,destination_balance_id,precise_amount,amount_precision,currency_policy_version,currency,status) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) ON CONFLICT(actor_user_id,idempotency_key) DO NOTHING`, in.ID, in.ActorID, in.IdempotencyKey, in.Fingerprint, in.Reference, in.WalletID, in.SourceBalanceID, in.DestinationBalanceID, in.Amount, in.Precision, in.PolicyVersion, in.Currency, in.Status)
	if err != nil {
		return Funding{}, false, err
	}
	created := tag.RowsAffected() == 1
	var out Funding
	err = tx.QueryRow(ctx, `SELECT id,actor_user_id,idempotency_key,request_fingerprint,reference,wallet_id,source_balance_id,destination_balance_id,precise_amount::text,amount_precision,currency_policy_version,currency,status,COALESCE(blnk_transaction_id,'') FROM wallet_synthetic_fundings WHERE actor_user_id=$1 AND idempotency_key=$2`, in.ActorID, in.IdempotencyKey).Scan(&out.ID, &out.ActorID, &out.IdempotencyKey, &out.Fingerprint, &out.Reference, &out.WalletID, &out.SourceBalanceID, &out.DestinationBalanceID, &out.Amount, &out.Precision, &out.PolicyVersion, &out.Currency, &out.Status, &out.BlnkTransactionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Funding{}, false, pgx.ErrNoRows
	}
	if err != nil {
		return Funding{}, false, err
	}
	if created {
		if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'wallet.synthetic_funding.initiating','synthetic_funding',$2)`, in.ActorID, in.ID); err != nil {
			return Funding{}, false, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return Funding{}, false, err
	}
	return out, created, nil
}
func (s *PostgresStore) Update(ctx context.Context, id, status, txnID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var actor string
	err = tx.QueryRow(ctx, `UPDATE wallet_synthetic_fundings SET status=$2,blnk_transaction_id=NULLIF($3,''),updated_at=now() WHERE id=$1 RETURNING actor_user_id`, id, status, txnID).Scan(&actor)
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,$2,'synthetic_funding',$3)`, actor, "wallet.synthetic_funding."+status, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

type PostgresWalletResolver struct {
	pool     *pgxpool.Pool
	ledgerID string
}

func NewPostgresWalletResolver(pool *pgxpool.Pool, ledgerID string) *PostgresWalletResolver {
	return &PostgresWalletResolver{pool: pool, ledgerID: ledgerID}
}
func (s *PostgresWalletResolver) ResolveActiveWallet(ctx context.Context, id string) (Wallet, error) {
	var w Wallet
	err := s.pool.QueryRow(ctx, `SELECT blnk_balance_id,currency,status FROM wallets WHERE id=$1 AND status='active' AND provisioning_state='ready' AND blnk_balance_id IS NOT NULL`, id).Scan(&w.BalanceID, &w.Currency, &w.Status)
	w.LedgerID = s.ledgerID
	return w, err
}
