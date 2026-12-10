package settlements

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

const maxSettlementItems = 10000

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }

const batchSelect = `SELECT id,merchant_user_id,currency,cutoff_at,amount_precision,
	gross_purchase_amount::text,purchase_fee_amount::text,merchant_net_purchase_amount::text,
	gross_refund_amount::text,refund_fee_amount::text,merchant_net_refund_amount::text,net_amount::text,
	status,created_by,COALESCE(approved_by,''),approved_at,cancelled_at,created_at,updated_at
	FROM wallet_merchant_settlement_batches`

type sourcePosting struct {
	sourceType, id, reference, gross, fee, net, currency string
	precision                                            int64
	createdAt                                            time.Time
}

func (s *PostgresStore) CreateBatch(ctx context.Context, in CreateRequest) (Batch, bool, error) {
	if s == nil || s.pool == nil || validateCreateRequest(in, time.Now().UTC()) != nil {
		return Batch{}, false, ErrInvalidRequest
	}
	in.CutoffAt = in.CutoffAt.UTC()
	fingerprint := requestFingerprint(in)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Batch{}, false, err
	}
	defer tx.Rollback(ctx)

	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "settlement-idempotency:"+in.ActorID+":"+in.IdempotencyKey); err != nil {
		return Batch{}, false, err
	}
	var existingID, existingFingerprint string
	err = tx.QueryRow(ctx, "SELECT id,request_fingerprint FROM wallet_merchant_settlement_batches WHERE created_by=$1 AND idempotency_key=$2", in.ActorID, in.IdempotencyKey).Scan(&existingID, &existingFingerprint)
	if err == nil {
		if existingFingerprint != fingerprint {
			return Batch{}, false, ErrIdempotencyConflict
		}
		existing, scanErr := scanBatch(tx.QueryRow(ctx, batchSelect+" WHERE id=$1", existingID))
		if scanErr != nil {
			return Batch{}, false, scanErr
		}
		if err = tx.Commit(ctx); err != nil {
			return Batch{}, false, err
		}
		return existing, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Batch{}, false, err
	}

	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "settlement-merchant:"+in.MerchantUserID+":"+in.Currency); err != nil {
		return Batch{}, false, err
	}
	var merchantStatus, userRole, userStatus string
	err = tx.QueryRow(ctx, `SELECT m.status,u.role,u.status FROM wallet_merchants m JOIN wallet_users u ON u.id=m.user_id
		WHERE m.user_id=$1 FOR SHARE OF m,u`, in.MerchantUserID).Scan(&merchantStatus, &userRole, &userStatus)
	if err != nil || merchantStatus != "active" || userRole != "merchant" || userStatus != "active" {
		return Batch{}, false, ErrInvalidRequest
	}

	purchases, err := loadSourcePostings(ctx, tx, in.MerchantUserID, in.Currency, in.CutoffAt, "purchase")
	if err != nil {
		return Batch{}, false, err
	}
	refunds, err := loadSourcePostings(ctx, tx, in.MerchantUserID, in.Currency, in.CutoffAt, "refund")
	if err != nil {
		return Batch{}, false, err
	}
	if len(purchases)+len(refunds) == 0 {
		return Batch{}, false, ErrNoSettlementItems
	}

	var precision int64
	for _, item := range append(append([]sourcePosting(nil), purchases...), refunds...) {
		if precision == 0 {
			precision = item.precision
		} else if precision != item.precision {
			return Batch{}, false, ErrPrecisionMismatch
		}
	}
	grossPurchase, purchaseFee, purchaseNet := new(big.Int), new(big.Int), new(big.Int)
	grossRefund, refundFee, refundNet := new(big.Int), new(big.Int), new(big.Int)
	for _, item := range purchases {
		gross, fee, net, parseErr := postingAmounts(item)
		if parseErr != nil {
			return Batch{}, false, parseErr
		}
		grossPurchase.Add(grossPurchase, gross)
		purchaseFee.Add(purchaseFee, fee)
		purchaseNet.Add(purchaseNet, net)
	}
	for _, item := range refunds {
		gross, fee, net, parseErr := postingAmounts(item)
		if parseErr != nil {
			return Batch{}, false, parseErr
		}
		grossRefund.Add(grossRefund, gross)
		refundFee.Add(refundFee, fee)
		refundNet.Add(refundNet, net)
	}
	netAmount := new(big.Int).Sub(new(big.Int).Set(purchaseNet), refundNet)
	if netAmount.Sign() <= 0 {
		return Batch{}, false, ErrNonPositiveSettlement
	}

	batchID, err := newSettlementID()
	if err != nil {
		return Batch{}, false, err
	}
	batch, err := scanBatch(tx.QueryRow(ctx, `INSERT INTO wallet_merchant_settlement_batches(
		id,merchant_user_id,currency,cutoff_at,amount_precision,gross_purchase_amount,purchase_fee_amount,merchant_net_purchase_amount,
		gross_refund_amount,refund_fee_amount,merchant_net_refund_amount,net_amount,idempotency_key,request_fingerprint,status,created_by)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,'draft',$15) RETURNING
		id,merchant_user_id,currency,cutoff_at,amount_precision,gross_purchase_amount::text,purchase_fee_amount::text,merchant_net_purchase_amount::text,
		gross_refund_amount::text,refund_fee_amount::text,merchant_net_refund_amount::text,net_amount::text,status,created_by,
		COALESCE(approved_by,''),approved_at,cancelled_at,created_at,updated_at`,
		batchID, in.MerchantUserID, in.Currency, in.CutoffAt, precision, grossPurchase.String(), purchaseFee.String(), purchaseNet.String(),
		grossRefund.String(), refundFee.String(), refundNet.String(), netAmount.String(), in.IdempotencyKey, fingerprint, in.ActorID))
	if err != nil {
		return Batch{}, false, err
	}

	for _, item := range append(purchases, refunds...) {
		itemID, idErr := newSettlementID()
		if idErr != nil {
			return Batch{}, false, idErr
		}
		signedNet := item.net
		if item.sourceType == "refund" {
			signed, ok := new(big.Int).SetString(item.net, 10)
			if !ok {
				return Batch{}, false, ErrInvalidRequest
			}
			signed.Neg(signed)
			signedNet = signed.String()
		}
		_, err = tx.Exec(ctx, `INSERT INTO wallet_merchant_settlement_items(
			id,batch_id,source_type,source_id,source_reference,gross_amount,fee_amount,merchant_net_amount,signed_net_amount,
			amount_precision,currency,source_created_at,allocation_status)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,'allocated')`,
			itemID, batch.ID, item.sourceType, item.id, item.reference, item.gross, item.fee, item.net, signedNet, item.precision, item.currency, item.createdAt)
		if err != nil {
			return Batch{}, false, err
		}
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id)
		VALUES($1,'merchant.settlement.batch.created','merchant_settlement_batch',$2,$2)`, in.ActorID, batch.ID); err != nil {
		return Batch{}, false, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Batch{}, false, err
	}
	return batch, true, nil
}

func loadSourcePostings(ctx context.Context, tx pgx.Tx, merchantID, currency string, cutoff time.Time, sourceType string) ([]sourcePosting, error) {
	var query string
	if sourceType == "purchase" {
		query = `SELECT p.id,p.reference,p.precise_amount::text,p.fee_amount::text,p.merchant_net_amount::text,p.amount_precision,p.currency,p.created_at
			FROM wallet_purchases p
			WHERE p.merchant_user_id=$1 AND p.currency=$2 AND p.status='applied' AND p.created_at<=$3
			AND NOT EXISTS (SELECT 1 FROM wallet_merchant_settlement_items i WHERE i.source_type='purchase' AND i.source_id=p.id AND i.allocation_status='allocated')
			ORDER BY p.created_at,p.id LIMIT $4 FOR UPDATE OF p`
	} else {
		query = `SELECT r.id,r.reference,r.precise_amount::text,r.fee_amount::text,r.merchant_net_amount::text,r.amount_precision,r.currency,r.created_at
			FROM wallet_purchase_refunds r
			WHERE r.actor_user_id=$1 AND r.currency=$2 AND r.status='applied' AND r.created_at<=$3
			AND NOT EXISTS (SELECT 1 FROM wallet_merchant_settlement_items i WHERE i.source_type='refund' AND i.source_id=r.id AND i.allocation_status='allocated')
			ORDER BY r.created_at,r.id LIMIT $4 FOR UPDATE OF r`
	}
	rows, err := tx.Query(ctx, query, merchantID, currency, cutoff, maxSettlementItems+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]sourcePosting, 0)
	for rows.Next() {
		item := sourcePosting{sourceType: sourceType}
		if err := rows.Scan(&item.id, &item.reference, &item.gross, &item.fee, &item.net, &item.precision, &item.currency, &item.createdAt); err != nil {
			return nil, err
		}
		if _, _, _, err := postingAmounts(item); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) > maxSettlementItems {
		return nil, ErrTooManySettlementItems
	}
	return out, nil
}

func postingAmounts(item sourcePosting) (*big.Int, *big.Int, *big.Int, error) {
	gross, grossOK := new(big.Int).SetString(item.gross, 10)
	fee, feeOK := new(big.Int).SetString(item.fee, 10)
	net, netOK := new(big.Int).SetString(item.net, 10)
	if !grossOK || !feeOK || !netOK || gross.Sign() <= 0 || fee.Sign() < 0 || net.Sign() <= 0 ||
		new(big.Int).Add(new(big.Int).Set(fee), net).Cmp(gross) != 0 {
		return nil, nil, nil, fmt.Errorf("%w: invalid source posting allocation", ErrInvalidRequest)
	}
	return gross, fee, net, nil
}

func (s *PostgresStore) GetBatch(ctx context.Context, id string) (Batch, []Item, error) {
	if s == nil || s.pool == nil || strings.TrimSpace(id) == "" {
		return Batch{}, nil, ErrInvalidRequest
	}
	batch, err := scanBatch(s.pool.QueryRow(ctx, batchSelect+" WHERE id=$1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Batch{}, nil, ErrNotFound
	}
	if err != nil {
		return Batch{}, nil, err
	}
	rows, err := s.pool.Query(ctx, `SELECT id,batch_id,source_type,source_id,source_reference,gross_amount::text,fee_amount::text,
		merchant_net_amount::text,signed_net_amount::text,amount_precision,currency,source_created_at,allocation_status,created_at
		FROM wallet_merchant_settlement_items WHERE batch_id=$1 ORDER BY source_created_at,id`, id)
	if err != nil {
		return Batch{}, nil, err
	}
	defer rows.Close()
	items := make([]Item, 0)
	for rows.Next() {
		var item Item
		if err := rows.Scan(&item.ID, &item.BatchID, &item.SourceType, &item.SourceID, &item.SourceReference, &item.GrossAmount, &item.FeeAmount, &item.MerchantNetAmount, &item.SignedNetAmount, &item.AmountPrecision, &item.Currency, &item.SourceCreatedAt, &item.AllocationStatus, &item.CreatedAt); err != nil {
			return Batch{}, nil, err
		}
		items = append(items, item)
	}
	return batch, items, rows.Err()
}

func (s *PostgresStore) ListBatches(ctx context.Context, filter ListFilter) ([]Batch, error) {
	if s == nil || s.pool == nil || validateListFilter(filter) != nil {
		return nil, ErrInvalidRequest
	}
	rows, err := s.pool.Query(ctx, batchSelect+` WHERE ($1='' OR merchant_user_id=$1) AND ($2='' OR currency=$2) AND ($3='' OR status=$3)
		ORDER BY created_at DESC,id DESC LIMIT $4 OFFSET $5`, filter.MerchantUserID, filter.Currency, filter.Status, filter.Limit, filter.Offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Batch, 0)
	for rows.Next() {
		item, scanErr := scanBatch(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *PostgresStore) ApproveBatch(ctx context.Context, id, checkerID string) (Batch, error) {
	if s == nil || s.pool == nil || strings.TrimSpace(id) == "" || strings.TrimSpace(checkerID) == "" || checkerID != strings.TrimSpace(checkerID) {
		return Batch{}, ErrInvalidRequest
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Batch{}, err
	}
	defer tx.Rollback(ctx)
	batch, err := scanBatch(tx.QueryRow(ctx, batchSelect+" WHERE id=$1 FOR UPDATE", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Batch{}, ErrNotFound
	}
	if err != nil {
		return Batch{}, err
	}
	if batch.Status == "approved" && batch.ApprovedBy == checkerID {
		if err := tx.Commit(ctx); err != nil {
			return Batch{}, err
		}
		return batch, nil
	}
	if batch.Status != "draft" {
		return Batch{}, ErrInvalidState
	}
	if batch.CreatedBy == checkerID {
		return Batch{}, ErrSelfApproval
	}
	batch, err = scanBatch(tx.QueryRow(ctx, `UPDATE wallet_merchant_settlement_batches SET status='approved',approved_by=$2,approved_at=now(),updated_at=now()
		WHERE id=$1 AND status='draft' RETURNING id,merchant_user_id,currency,cutoff_at,amount_precision,
		gross_purchase_amount::text,purchase_fee_amount::text,merchant_net_purchase_amount::text,gross_refund_amount::text,
		refund_fee_amount::text,merchant_net_refund_amount::text,net_amount::text,status,created_by,COALESCE(approved_by,''),
		approved_at,cancelled_at,created_at,updated_at`, id, checkerID))
	if err != nil {
		return Batch{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id)
		VALUES($1,'merchant.settlement.batch.approved','merchant_settlement_batch',$2,$2)`, checkerID, id); err != nil {
		return Batch{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Batch{}, err
	}
	return batch, nil
}

func (s *PostgresStore) CancelBatch(ctx context.Context, id, actorID string) (Batch, error) {
	if s == nil || s.pool == nil || strings.TrimSpace(id) == "" || strings.TrimSpace(actorID) == "" || actorID != strings.TrimSpace(actorID) {
		return Batch{}, ErrInvalidRequest
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Batch{}, err
	}
	defer tx.Rollback(ctx)
	batch, err := scanBatch(tx.QueryRow(ctx, batchSelect+" WHERE id=$1 FOR UPDATE", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Batch{}, ErrNotFound
	}
	if err != nil {
		return Batch{}, err
	}
	if batch.Status == "cancelled" {
		if err := tx.Commit(ctx); err != nil {
			return Batch{}, err
		}
		return batch, nil
	}
	if batch.Status != "draft" {
		return Batch{}, ErrInvalidState
	}
	batch, err = scanBatch(tx.QueryRow(ctx, `UPDATE wallet_merchant_settlement_batches SET status='cancelled',cancelled_at=now(),updated_at=now()
		WHERE id=$1 AND status='draft' RETURNING id,merchant_user_id,currency,cutoff_at,amount_precision,
		gross_purchase_amount::text,purchase_fee_amount::text,merchant_net_purchase_amount::text,gross_refund_amount::text,
		refund_fee_amount::text,merchant_net_refund_amount::text,net_amount::text,status,created_by,COALESCE(approved_by,''),
		approved_at,cancelled_at,created_at,updated_at`, id))
	if err != nil {
		return Batch{}, err
	}
	if _, err = tx.Exec(ctx, "UPDATE wallet_merchant_settlement_items SET allocation_status='released' WHERE batch_id=$1 AND allocation_status='allocated'", id); err != nil {
		return Batch{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id)
		VALUES($1,'merchant.settlement.batch.cancelled','merchant_settlement_batch',$2,$2)`, actorID, id); err != nil {
		return Batch{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Batch{}, err
	}
	return batch, nil
}

func scanBatch(row pgx.Row) (Batch, error) {
	var item Batch
	var approvedAt, cancelledAt pgtype.Timestamptz
	err := row.Scan(&item.ID, &item.MerchantUserID, &item.Currency, &item.CutoffAt, &item.AmountPrecision,
		&item.GrossPurchaseAmount, &item.PurchaseFeeAmount, &item.MerchantNetPurchaseAmount,
		&item.GrossRefundAmount, &item.RefundFeeAmount, &item.MerchantNetRefundAmount, &item.NetAmount,
		&item.Status, &item.CreatedBy, &item.ApprovedBy, &approvedAt, &cancelledAt, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		return Batch{}, err
	}
	if approvedAt.Valid {
		value := approvedAt.Time
		item.ApprovedAt = &value
	}
	if cancelledAt.Valid {
		value := cancelledAt.Time
		item.CancelledAt = &value
	}
	return item, nil
}

func newSettlementID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "stl_" + hex.EncodeToString(raw[:]), nil
}
