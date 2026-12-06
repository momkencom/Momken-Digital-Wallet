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
	tag, err := s.pool.Exec(ctx, `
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
	row := s.pool.QueryRow(ctx, `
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
	return out, created, err
}

func (s *PostgresStore) Update(ctx context.Context, id, status, txnID string) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE wallet_transfers SET status=$2, blnk_transaction_id=NULLIF($3, ''), updated_at=now()
		WHERE id=$1
	`, id, status, txnID)
	return err
}
