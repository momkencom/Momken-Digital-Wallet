package transfers

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }

// LockTransfer serializes every ledger side effect for one transfer across all
// API instances. A session advisory lock is automatically released if the
// process or database connection dies, and requires no schema migration.
func (s *PostgresStore) LockTransfer(ctx context.Context, id string) (func(), error) {
	// Use a dedicated connection: the lock must outlive individual queries,
	// while ordinary store methods continue using the pool. This also avoids
	// deadlocking a pool configured with only one connection.
	conn, err := pgx.ConnectConfig(ctx, s.pool.Config().ConnConfig.Copy())
	if err != nil {
		return nil, err
	}
	const lockKey = "momken-wallet-transfer:"
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended($1, 0))`, lockKey+id); err != nil {
		_ = conn.Close(context.Background())
		return nil, err
	}
	return func() {
		_, _ = conn.Exec(context.Background(), `SELECT pg_advisory_unlock(hashtextextended($1, 0))`, lockKey+id)
		_ = conn.Close(context.Background())
	}, nil
}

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
	if !ValidStatusTransition(previousStatus, status) {
		return ErrInvalidStatusTransition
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

func (s *PostgresStore) ListByActor(ctx context.Context, actorID string, limit int, cursor *PageCursor) ([]Transfer, error) {
	if limit < 1 || limit > 101 {
		return nil, errors.New("invalid transfer history limit")
	}
	var before time.Time
	var beforeID string
	if cursor != nil {
		before, beforeID = cursor.CreatedAt, cursor.ID
	}
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.precise_amount::text, t.currency, t.description, t.status, t.created_at,
			CASE WHEN source_wallet.owner_user_id=$1 THEN 'outgoing' ELSE 'incoming' END AS direction,
			COALESCE(NULLIF(counterparty.display_name,''),'Momken customer') AS counterparty_name,
			counterparty.account_number
		FROM wallet_transfers t
		JOIN wallets source_wallet ON source_wallet.id=t.source_wallet_id
		JOIN wallets destination_wallet ON destination_wallet.id=t.destination_wallet_id
		JOIN wallet_users counterparty ON counterparty.id=CASE
			WHEN source_wallet.owner_user_id=$1 THEN destination_wallet.owner_user_id
			ELSE source_wallet.owner_user_id END
		WHERE (source_wallet.owner_user_id=$1 OR destination_wallet.owner_user_id=$1)
		AND ($2::timestamptz IS NULL OR (t.created_at,t.id) < ($2,$3))
		ORDER BY t.created_at DESC, t.id DESC LIMIT $4
	`, actorID, nullableTime(cursor, before), nullableString(cursor, beforeID), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]Transfer, 0, limit)
	for rows.Next() {
		var item Transfer
		if err := rows.Scan(&item.ID, &item.Amount, &item.Currency, &item.Description, &item.Status, &item.CreatedAt, &item.Direction, &item.CounterpartyName, &item.CounterpartyAccountNumber); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *PostgresStore) GetByActor(ctx context.Context, actorID, id string) (Transfer, bool, error) {
	var item Transfer
	err := s.pool.QueryRow(ctx, `
		SELECT t.id, t.precise_amount::text, t.currency, t.description, t.status, t.created_at,
			CASE WHEN source_wallet.owner_user_id=$1 THEN 'outgoing' ELSE 'incoming' END AS direction,
			COALESCE(NULLIF(counterparty.display_name,''),'Momken customer') AS counterparty_name,
			counterparty.account_number
		FROM wallet_transfers t
		JOIN wallets source_wallet ON source_wallet.id=t.source_wallet_id
		JOIN wallets destination_wallet ON destination_wallet.id=t.destination_wallet_id
		JOIN wallet_users counterparty ON counterparty.id=CASE
			WHEN source_wallet.owner_user_id=$1 THEN destination_wallet.owner_user_id
			ELSE source_wallet.owner_user_id END
		WHERE (source_wallet.owner_user_id=$1 OR destination_wallet.owner_user_id=$1) AND t.id=$2
	`, actorID, id).Scan(&item.ID, &item.Amount, &item.Currency, &item.Description, &item.Status, &item.CreatedAt, &item.Direction, &item.CounterpartyName, &item.CounterpartyAccountNumber)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transfer{}, false, nil
	}
	if err != nil {
		return Transfer{}, false, err
	}
	return item, true, nil
}

func nullableTime(cursor *PageCursor, value time.Time) any {
	if cursor == nil {
		return nil
	}
	return value
}
func nullableString(cursor *PageCursor, value string) any {
	if cursor == nil {
		return nil
	}
	return value
}

func (s *PostgresStore) ListReconciliation(ctx context.Context, limit int) ([]Transfer, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("invalid reconciliation limit")
	}
	rows, err := s.pool.Query(ctx, `SELECT id,reference,status,COALESCE(blnk_transaction_id,''),created_at,precise_amount::text,amount_precision,currency,source_balance_id,destination_balance_id FROM wallet_transfers WHERE status IN ('initiating','pending','unknown') ORDER BY created_at ASC,id ASC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]Transfer, 0, limit)
	for rows.Next() {
		var item Transfer
		if err := rows.Scan(&item.ID, &item.Reference, &item.Status, &item.BlnkTransactionID, &item.CreatedAt, &item.Amount, &item.Precision, &item.Currency, &item.SourceBalanceID, &item.DestinationBalanceID); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
func (s *PostgresStore) GetReconciliation(ctx context.Context, id string) (Transfer, bool, error) {
	var item Transfer
	err := s.pool.QueryRow(ctx, `SELECT id,reference,status,COALESCE(blnk_transaction_id,''),created_at,precise_amount::text,amount_precision,currency,source_balance_id,destination_balance_id FROM wallet_transfers WHERE id=$1`, id).Scan(&item.ID, &item.Reference, &item.Status, &item.BlnkTransactionID, &item.CreatedAt, &item.Amount, &item.Precision, &item.Currency, &item.SourceBalanceID, &item.DestinationBalanceID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Transfer{}, false, nil
	}
	if err != nil {
		return Transfer{}, false, err
	}
	return item, true, nil
}
func (s *PostgresStore) SaveReconciled(ctx context.Context, item Transfer) error {
	return s.Update(ctx, item.ID, item.Status, item.BlnkTransactionID)
}

// ListAdminTransfers returns a bounded, read-only operational transfer index.
func (s *PostgresStore) ListAdminTransfers(ctx context.Context, limit int) ([]AdminTransfer, error) {
	if limit < 1 || limit > 100 {
		return nil, errors.New("invalid admin transfer list limit")
	}
	rows, err := s.pool.Query(ctx, `SELECT id,actor_id,reference,source_wallet_id,destination_wallet_id,precise_amount::text,amount_precision,currency,description,status,created_at
		FROM wallet_transfers ORDER BY created_at DESC,id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]AdminTransfer, 0, limit)
	for rows.Next() {
		var item AdminTransfer
		if err := rows.Scan(&item.ID, &item.ActorID, &item.Reference, &item.SourceWalletID, &item.DestinationWalletID, &item.Amount, &item.Precision, &item.Currency, &item.Description, &item.Status, &item.CreatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
