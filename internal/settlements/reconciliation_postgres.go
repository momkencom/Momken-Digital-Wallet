package settlements

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

func (s *PostgresStore) LoadReconciliationSources(ctx context.Context, batchID string) (Batch, []ReconciliationSource, error) {
	if s == nil || s.pool == nil || strings.TrimSpace(batchID) == "" || batchID != strings.TrimSpace(batchID) {
		return Batch{}, nil, ErrInvalidRequest
	}
	batch, err := scanBatch(s.pool.QueryRow(ctx, batchSelect+" WHERE id=$1", batchID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Batch{}, nil, ErrNotFound
	}
	if err != nil {
		return Batch{}, nil, err
	}
	if batch.Status != "approved" {
		return batch, nil, ErrInvalidState
	}
	rows, err := s.pool.Query(ctx, `SELECT
		i.id,i.batch_id,i.source_type,i.source_id,i.source_reference,i.gross_amount::text,i.fee_amount::text,
		i.merchant_net_amount::text,i.signed_net_amount::text,i.amount_precision,i.currency,i.source_created_at,
		i.allocation_status,i.created_at,
		COALESCE(p.source_balance_id,r.source_balance_id,''),COALESCE(p.destination_balance_id,r.destination_balance_id,''),
		COALESCE(p.fee_balance_id,r.fee_balance_id,''),COALESCE(p.status,r.status,''),COALESCE(p.reference,r.reference,'')
		FROM wallet_merchant_settlement_items i
		LEFT JOIN wallet_purchases p ON i.source_type='purchase' AND p.id=i.source_id
		LEFT JOIN wallet_purchase_refunds r ON i.source_type='refund' AND r.id=i.source_id
		WHERE i.batch_id=$1 ORDER BY i.source_created_at,i.id`, batchID)
	if err != nil {
		return Batch{}, nil, err
	}
	defer rows.Close()
	sources := make([]ReconciliationSource, 0)
	for rows.Next() {
		var source ReconciliationSource
		item := &source.Item
		if err := rows.Scan(&item.ID, &item.BatchID, &item.SourceType, &item.SourceID, &item.SourceReference,
			&item.GrossAmount, &item.FeeAmount, &item.MerchantNetAmount, &item.SignedNetAmount, &item.AmountPrecision,
			&item.Currency, &item.SourceCreatedAt, &item.AllocationStatus, &item.CreatedAt,
			&source.SourceBalanceID, &source.DestinationBalanceID, &source.FeeBalanceID, &source.SourceStatus, &source.StoredReference); err != nil {
			return Batch{}, nil, err
		}
		sources = append(sources, source)
	}
	if err := rows.Err(); err != nil {
		return Batch{}, nil, err
	}
	return batch, sources, nil
}

func (s *PostgresStore) SaveReconciliationRun(ctx context.Context, run ReconciliationRun, items []ReconciliationItem) (ReconciliationRun, error) {
	if s == nil || s.pool == nil || strings.TrimSpace(run.ID) == "" || strings.TrimSpace(run.BatchID) == "" ||
		strings.TrimSpace(run.CreatedBy) == "" || len(items) == 0 || run.TotalItems != len(items) ||
		run.MatchedItems+run.ExceptionItems+run.UnknownItems != run.TotalItems {
		return ReconciliationRun{}, ErrInvalidRequest
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ReconciliationRun{}, err
	}
	defer tx.Rollback(ctx)
	var batchStatus string
	if err = tx.QueryRow(ctx, `SELECT status FROM wallet_merchant_settlement_batches WHERE id=$1 FOR UPDATE`, run.BatchID).Scan(&batchStatus); errors.Is(err, pgx.ErrNoRows) {
		return ReconciliationRun{}, ErrNotFound
	} else if err != nil {
		return ReconciliationRun{}, err
	}
	if batchStatus != "approved" {
		return ReconciliationRun{}, ErrInvalidState
	}
	var adminExists bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_users WHERE id=$1 AND role='admin' AND status='active')`, run.CreatedBy).Scan(&adminExists); err != nil {
		return ReconciliationRun{}, err
	}
	if !adminExists {
		return ReconciliationRun{}, ErrInvalidRequest
	}
	itemIDs := make([]string, 0, len(items))
	seen := make(map[string]struct{}, len(items))
	for _, item := range items {
		if strings.TrimSpace(item.SettlementItemID) == "" || (item.Status != "matched" && item.Status != "missing" && item.Status != "mismatch" && item.Status != "unknown") {
			return ReconciliationRun{}, ErrInvalidRequest
		}
		if _, duplicate := seen[item.SettlementItemID]; duplicate {
			return ReconciliationRun{}, ErrInvalidRequest
		}
		seen[item.SettlementItemID] = struct{}{}
		itemIDs = append(itemIDs, item.SettlementItemID)
	}
	var allocatedCount int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM wallet_merchant_settlement_items WHERE batch_id=$1 AND allocation_status='allocated' AND id=ANY($2::text[])`, run.BatchID, itemIDs).Scan(&allocatedCount); err != nil {
		return ReconciliationRun{}, err
	}
	if allocatedCount != len(items) {
		return ReconciliationRun{}, ErrInvalidRequest
	}
	_, err = tx.Exec(ctx, `INSERT INTO wallet_merchant_settlement_reconciliation_runs(
		id,batch_id,status,total_items,matched_items,exception_items,unknown_items,created_by,created_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, run.ID, run.BatchID, run.Status, run.TotalItems,
		run.MatchedItems, run.ExceptionItems, run.UnknownItems, run.CreatedBy, run.CreatedAt)
	if err != nil {
		return ReconciliationRun{}, err
	}
	for _, item := range items {
		itemID, idErr := newReconciliationItemID()
		if idErr != nil {
			return ReconciliationRun{}, idErr
		}
		if item.Status == "matched" && item.ReasonCode != "" || item.Status != "matched" && strings.TrimSpace(item.ReasonCode) == "" {
			return ReconciliationRun{}, ErrInvalidRequest
		}
		_, err = tx.Exec(ctx, `INSERT INTO wallet_merchant_settlement_reconciliation_items(
			id,run_id,settlement_item_id,source_type,source_id,source_reference,status,reason_code,ledger_transaction_id,checked_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, itemID, run.ID, item.SettlementItemID, item.SourceType,
			item.SourceID, item.SourceReference, item.Status, item.ReasonCode, item.LedgerTransactionID, item.CheckedAt)
		if err != nil {
			return ReconciliationRun{}, err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id)
		VALUES($1,'merchant.settlement.batch.reconciled','merchant_settlement_batch',$2,$3)`, run.CreatedBy, run.BatchID, run.ID); err != nil {
		return ReconciliationRun{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return ReconciliationRun{}, err
	}
	return run, nil
}

func (s *PostgresStore) ListReconciliationRuns(ctx context.Context, batchID string, limit int) ([]ReconciliationRun, error) {
	if s == nil || s.pool == nil || strings.TrimSpace(batchID) == "" || limit < 1 || limit > 100 {
		return nil, ErrInvalidRequest
	}
	rows, err := s.pool.Query(ctx, `SELECT id,batch_id,status,total_items,matched_items,exception_items,unknown_items,created_by,created_at
		FROM wallet_merchant_settlement_reconciliation_runs WHERE batch_id=$1 ORDER BY created_at DESC,id DESC LIMIT $2`, batchID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ReconciliationRun, 0)
	for rows.Next() {
		var run ReconciliationRun
		if err := rows.Scan(&run.ID, &run.BatchID, &run.Status, &run.TotalItems, &run.MatchedItems, &run.ExceptionItems,
			&run.UnknownItems, &run.CreatedBy, &run.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, run)
	}
	return out, rows.Err()
}

func (s *PostgresStore) GetReconciliationRun(ctx context.Context, batchID, runID string) (ReconciliationRun, []ReconciliationItem, error) {
	if s == nil || s.pool == nil || strings.TrimSpace(batchID) == "" || strings.TrimSpace(runID) == "" {
		return ReconciliationRun{}, nil, ErrInvalidRequest
	}
	var run ReconciliationRun
	err := s.pool.QueryRow(ctx, `SELECT id,batch_id,status,total_items,matched_items,exception_items,unknown_items,created_by,created_at
		FROM wallet_merchant_settlement_reconciliation_runs WHERE batch_id=$1 AND id=$2`, batchID, runID).Scan(
		&run.ID, &run.BatchID, &run.Status, &run.TotalItems, &run.MatchedItems, &run.ExceptionItems, &run.UnknownItems, &run.CreatedBy, &run.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ReconciliationRun{}, nil, ErrReconciliationNotFound
	}
	if err != nil {
		return ReconciliationRun{}, nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id,run_id,settlement_item_id,source_type,source_id,source_reference,status,reason_code,ledger_transaction_id,checked_at
		FROM wallet_merchant_settlement_reconciliation_items WHERE run_id=$1 ORDER BY source_type,source_id,id`, runID)
	if err != nil {
		return ReconciliationRun{}, nil, err
	}
	defer rows.Close()
	items := make([]ReconciliationItem, 0, run.TotalItems)
	for rows.Next() {
		var item ReconciliationItem
		if err := rows.Scan(&item.ID, &item.RunID, &item.SettlementItemID, &item.SourceType, &item.SourceID,
			&item.SourceReference, &item.Status, &item.ReasonCode, &item.LedgerTransactionID, &item.CheckedAt); err != nil {
			return ReconciliationRun{}, nil, err
		}
		items = append(items, item)
	}
	return run, items, rows.Err()
}

func newReconciliationItemID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate settlement reconciliation item ID: %w", err)
	}
	return "sri_" + hex.EncodeToString(raw[:]), nil
}
