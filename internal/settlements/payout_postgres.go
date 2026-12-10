package settlements

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

const payoutSelect = `SELECT id,batch_id,merchant_user_id,beneficiary_id,reconciliation_run_id,currency,amount::text,amount_precision,status,created_by,COALESCE(approved_by,''),idempotency_key FROM wallet_merchant_payouts`

func (s *PostgresStore) CreatePayout(ctx context.Context, in CreatePayoutRequest) (Payout, error) {
	if s == nil || s.pool == nil {
		return Payout{}, ErrInvalidRequest
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Payout{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "payout-idempotency:"+in.ActorID+":"+in.IdempotencyKey); err != nil {
		return Payout{}, err
	}
	var existingID, existingFingerprint string
	fingerprintBytes := sha256.Sum256([]byte(in.ActorID + "\x00" + in.BatchID + "\x00" + in.BeneficiaryReference))
	fingerprint := hex.EncodeToString(fingerprintBytes[:])
	err = tx.QueryRow(ctx, "SELECT id,request_fingerprint FROM wallet_merchant_payouts WHERE created_by=$1 AND idempotency_key=$2", in.ActorID, in.IdempotencyKey).Scan(&existingID, &existingFingerprint)
	if err == nil {
		if existingFingerprint != fingerprint {
			return Payout{}, ErrIdempotencyConflict
		}
		p, scanErr := scanPayout(tx.QueryRow(ctx, payoutSelect+" WHERE id=$1", existingID))
		if scanErr != nil {
			return Payout{}, scanErr
		}
		if err = tx.Commit(ctx); err != nil {
			return Payout{}, err
		}
		return p, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Payout{}, err
	}
	var merchant, currency, runID, reconciliationStatus, beneficiaryMerchant, beneficiaryStatus string
	var amount string
	var precision int64
	err = tx.QueryRow(ctx, `SELECT b.merchant_user_id,b.currency,b.net_amount::text,b.amount_precision,r.id,r.status,ben.merchant_user_id,ben.status
	 FROM wallet_merchant_settlement_batches b
	 JOIN LATERAL (SELECT id,status FROM wallet_merchant_settlement_reconciliation_runs WHERE batch_id=b.id ORDER BY created_at DESC,id DESC LIMIT 1) r ON true
	 JOIN wallet_merchant_payout_beneficiaries ben ON ben.id=$2
	 WHERE b.id=$1 AND b.status='approved' FOR SHARE OF b,ben`, in.BatchID, in.BeneficiaryReference).Scan(&merchant, &currency, &amount, &precision, &runID, &reconciliationStatus, &beneficiaryMerchant, &beneficiaryStatus)
	if err != nil {
		return Payout{}, ErrPayoutNotEligible
	}
	eligibility := PayoutEligibility{BatchStatus: "approved", LatestReconciliationStatus: reconciliationStatus, BeneficiaryStatus: beneficiaryStatus, BeneficiaryMerchantID: beneficiaryMerchant, BatchMerchantID: merchant}
	if err = validatePayoutRequest(in, eligibility); err != nil {
		return Payout{}, err
	}
	id, err := newPayoutID()
	if err != nil {
		return Payout{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO wallet_merchant_payouts(id,batch_id,merchant_user_id,beneficiary_id,reconciliation_run_id,currency,amount,amount_precision,idempotency_key,request_fingerprint,created_by)
	 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, id, in.BatchID, merchant, in.BeneficiaryReference, runID, currency, amount, precision, in.IdempotencyKey, fingerprint, in.ActorID)
	if err != nil {
		return Payout{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO wallet_merchant_payout_events(id,payout_id,event_type,to_status,actor_user_id,correlation_id) VALUES($1,$2,'created','pending_approval',$3,$2)`, id+"_created", id, in.ActorID)
	if err != nil {
		return Payout{}, err
	}
	p, err := scanPayout(tx.QueryRow(ctx, payoutSelect+" WHERE id=$1", id))
	if err != nil {
		return Payout{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Payout{}, err
	}
	return p, nil
}

func (s *PostgresStore) ApprovePayout(ctx context.Context, id, checker string) (Payout, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Payout{}, err
	}
	defer tx.Rollback(ctx)
	var maker, status string
	err = tx.QueryRow(ctx, "SELECT created_by,status FROM wallet_merchant_payouts WHERE id=$1 FOR UPDATE", id).Scan(&maker, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Payout{}, ErrNotFound
	}
	if err != nil {
		return Payout{}, err
	}
	if maker == checker {
		return Payout{}, ErrPayoutSelfApproval
	}
	if status != "pending_approval" {
		return Payout{}, ErrInvalidState
	}
	if _, err = tx.Exec(ctx, "UPDATE wallet_merchant_payouts SET status='queued',approved_by=$2,approved_at=now(),updated_at=now() WHERE id=$1", id, checker); err != nil {
		return Payout{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_merchant_payout_events(id,payout_id,event_type,from_status,to_status,actor_user_id,correlation_id) VALUES($1,$2,'approved','pending_approval','queued',$3,$2)`, id+"_approved", id, checker); err != nil {
		return Payout{}, err
	}
	p, err := scanPayout(tx.QueryRow(ctx, payoutSelect+" WHERE id=$1", id))
	if err != nil {
		return Payout{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Payout{}, err
	}
	return p, nil
}

func (s *PostgresStore) GetPayout(ctx context.Context, id string) (Payout, error) {
	p, err := scanPayout(s.pool.QueryRow(ctx, payoutSelect+" WHERE id=$1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Payout{}, ErrNotFound
	}
	return p, err
}
func (s *PostgresStore) ListPayouts(ctx context.Context, limit, offset int, status string) ([]Payout, error) {
	rows, err := s.pool.Query(ctx, payoutSelect+` WHERE ($1='' OR status=$1) ORDER BY created_at DESC,id DESC LIMIT $2 OFFSET $3`, status, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Payout, 0)
	for rows.Next() {
		p, e := scanPayout(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

type payoutScanner interface{ Scan(...any) error }

func scanPayout(row payoutScanner) (Payout, error) {
	var p Payout
	err := row.Scan(&p.ID, &p.BatchID, &p.MerchantUserID, &p.BeneficiaryReference, &p.ReconciliationRunID, &p.Currency, &p.Amount, &p.AmountPrecision, &p.Status, &p.CreatedBy, &p.ApprovedBy, &p.IdempotencyKey)
	return p, err
}
func newPayoutID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate payout id: %w", err)
	}
	return "mpo_" + hex.EncodeToString(b[:]), nil
}
