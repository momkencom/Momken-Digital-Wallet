package transfers

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }

func (s *PostgresStore) Reserve(ctx context.Context, in Transfer) (Transfer, bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Transfer{}, false, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `
		INSERT INTO wallet_transfers (
			id, actor_id, idempotency_key, request_fingerprint, reference,
			source_wallet_id, destination_wallet_id, source_balance_id, destination_balance_id,
			precise_amount, amount_precision, currency_policy_version, currency, description, status
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)
		ON CONFLICT (actor_id, idempotency_key) DO NOTHING
	`, in.ID, in.ActorID, in.IdempotencyKey, in.RequestFingerprint, in.Reference,
		in.SourceWalletID, in.DestinationWalletID, in.SourceBalanceID, in.DestinationBalanceID,
		in.Amount, in.Precision, in.CurrencyPolicyVersion, in.Currency, in.Description, in.Status)
	if err != nil {
		return Transfer{}, false, err
	}
	created := tag.RowsAffected() == 1
	row := tx.QueryRow(ctx, `
		SELECT id, actor_id, idempotency_key, request_fingerprint, reference,
			source_wallet_id, destination_wallet_id, source_balance_id, destination_balance_id,
			precise_amount::text, amount_precision, currency_policy_version, currency, description, status, COALESCE(blnk_transaction_id, '')
		FROM wallet_transfers WHERE actor_id=$1 AND idempotency_key=$2
	`, in.ActorID, in.IdempotencyKey)
	var out Transfer
	err = row.Scan(&out.ID, &out.ActorID, &out.IdempotencyKey, &out.RequestFingerprint, &out.Reference,
		&out.SourceWalletID, &out.DestinationWalletID, &out.SourceBalanceID, &out.DestinationBalanceID,
		&out.Amount, &out.Precision, &out.CurrencyPolicyVersion, &out.Currency, &out.Description, &out.Status, &out.BlnkTransactionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transfer{}, false, pgx.ErrNoRows
	}
	if err != nil {
		return Transfer{}, false, err
	}
	if created {
		if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id)
			VALUES($1,'wallet.transfer.initiated','wallet_transfer',$2,$2)`, out.ActorID, out.ID); err != nil {
			return Transfer{}, false, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return Transfer{}, false, err
	}
	return out, created, nil
}

func (s *PostgresStore) Update(ctx context.Context, id, status, txnID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var actorID, previousStatus string
	if err := tx.QueryRow(ctx, `SELECT actor_id,status FROM wallet_transfers WHERE id=$1 FOR UPDATE`, id).Scan(&actorID, &previousStatus); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE wallet_transfers SET status=$2, blnk_transaction_id=COALESCE(NULLIF($3,''),blnk_transaction_id), updated_at=now() WHERE id=$1`, id, status, txnID); err != nil {
		return err
	}
	if previousStatus != status {
		if _, err := tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id)
			VALUES($1,$2,'wallet_transfer',$3,$3)`, actorID, "wallet.transfer."+status, id); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
