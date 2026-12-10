package settlements

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/jackc/pgx/v5"
)

const beneficiarySelect = `SELECT id,merchant_user_id,provider_key,provider_reference,status,created_by,COALESCE(verified_by,''),COALESCE(verification_method,''),COALESCE(verification_reference,''),created_at::text,COALESCE(verified_at::text,'') FROM wallet_merchant_payout_beneficiaries`

type beneficiaryScanner interface{ Scan(...any) error }

func scanBeneficiary(row beneficiaryScanner) (Beneficiary, error) {
	var b Beneficiary
	err := row.Scan(&b.ID, &b.MerchantUserID, &b.ProviderKey, &b.ProviderReference, &b.Status, &b.CreatedBy, &b.VerifiedBy, &b.VerificationMethod, &b.VerificationReference, &b.CreatedAt, &b.VerifiedAt)
	return b, err
}
func (s *PostgresStore) CreateBeneficiary(ctx context.Context, in CreateBeneficiaryRequest) (Beneficiary, error) {
	if s == nil || s.pool == nil {
		return Beneficiary{}, ErrInvalidRequest
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Beneficiary{}, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1,0))", "beneficiary-idempotency:"+in.ActorID+":"+in.IdempotencyKey); err != nil {
		return Beneficiary{}, err
	}
	sum := sha256.Sum256([]byte(in.ActorID + "\x00" + in.MerchantUserID + "\x00" + in.ProviderKey + "\x00" + in.ProviderReference))
	fingerprint := hex.EncodeToString(sum[:])
	var existingID, existingFingerprint string
	err = tx.QueryRow(ctx, "SELECT id,request_fingerprint FROM wallet_merchant_payout_beneficiaries WHERE created_by=$1 AND idempotency_key=$2", in.ActorID, in.IdempotencyKey).Scan(&existingID, &existingFingerprint)
	if err == nil {
		if existingFingerprint != fingerprint {
			return Beneficiary{}, ErrIdempotencyConflict
		}
		b, e := scanBeneficiary(tx.QueryRow(ctx, beneficiarySelect+" WHERE id=$1", existingID))
		if e != nil {
			return Beneficiary{}, e
		}
		if e = tx.Commit(ctx); e != nil {
			return Beneficiary{}, e
		}
		return b, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Beneficiary{}, err
	}
	id, err := newPayoutID()
	if err != nil {
		return Beneficiary{}, err
	}
	id = "mbn_" + id[4:]
	_, err = tx.Exec(ctx, `INSERT INTO wallet_merchant_payout_beneficiaries(id,merchant_user_id,provider_key,provider_reference,status,created_by,idempotency_key,request_fingerprint) VALUES($1,$2,$3,$4,'pending',$5,$6,$7)`, id, in.MerchantUserID, in.ProviderKey, in.ProviderReference, in.ActorID, in.IdempotencyKey, fingerprint)
	if err != nil {
		return Beneficiary{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO wallet_merchant_beneficiary_events(id,beneficiary_id,event_type,to_status,actor_user_id,correlation_id) VALUES($1,$2,'submitted','pending',$3,$2)`, id+"_submitted", id, in.ActorID)
	if err != nil {
		return Beneficiary{}, err
	}
	b, err := scanBeneficiary(tx.QueryRow(ctx, beneficiarySelect+" WHERE id=$1", id))
	if err != nil {
		return Beneficiary{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Beneficiary{}, err
	}
	return b, nil
}
func (s *PostgresStore) VerifyBeneficiary(ctx context.Context, in VerifyBeneficiaryRequest) (Beneficiary, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Beneficiary{}, err
	}
	defer tx.Rollback(ctx)
	var maker, status string
	err = tx.QueryRow(ctx, "SELECT created_by,status FROM wallet_merchant_payout_beneficiaries WHERE id=$1 FOR UPDATE", in.BeneficiaryID).Scan(&maker, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Beneficiary{}, ErrBeneficiaryNotFound
	}
	if err != nil {
		return Beneficiary{}, err
	}
	if err = validateBeneficiaryVerification(status, maker, in.ActorID); err != nil {
		return Beneficiary{}, err
	}
	_, err = tx.Exec(ctx, `UPDATE wallet_merchant_payout_beneficiaries SET status='verified',verified_by=$2,verified_at=now(),verification_method=$3,verification_reference=$4,updated_at=now() WHERE id=$1`, in.BeneficiaryID, in.ActorID, in.VerificationMethod, in.VerificationReference)
	if err != nil {
		return Beneficiary{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO wallet_merchant_beneficiary_events(id,beneficiary_id,event_type,from_status,to_status,actor_user_id,verification_method,verification_reference,correlation_id) VALUES($1,$2,'verified','pending','verified',$3,$4,$5,$2)`, in.BeneficiaryID+"_verified", in.BeneficiaryID, in.ActorID, in.VerificationMethod, in.VerificationReference)
	if err != nil {
		return Beneficiary{}, err
	}
	b, err := scanBeneficiary(tx.QueryRow(ctx, beneficiarySelect+" WHERE id=$1", in.BeneficiaryID))
	if err != nil {
		return Beneficiary{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Beneficiary{}, err
	}
	return b, nil
}
func (s *PostgresStore) DisableBeneficiary(ctx context.Context, id, actor string) (Beneficiary, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Beneficiary{}, err
	}
	defer tx.Rollback(ctx)
	var status string
	err = tx.QueryRow(ctx, "SELECT status FROM wallet_merchant_payout_beneficiaries WHERE id=$1 FOR UPDATE", id).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Beneficiary{}, ErrBeneficiaryNotFound
	}
	if err != nil {
		return Beneficiary{}, err
	}
	if !beneficiaryTransitionAllowed(status, "disabled") {
		return Beneficiary{}, ErrInvalidState
	}
	_, err = tx.Exec(ctx, `UPDATE wallet_merchant_payout_beneficiaries SET status='disabled',verified_by=NULL,verified_at=NULL,verification_method=NULL,verification_reference=NULL,updated_at=now() WHERE id=$1`, id)
	if err != nil {
		return Beneficiary{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO wallet_merchant_beneficiary_events(id,beneficiary_id,event_type,from_status,to_status,actor_user_id,correlation_id) VALUES($1,$2,'disabled','verified','disabled',$3,$2)`, id+"_disabled", id, actor)
	if err != nil {
		return Beneficiary{}, err
	}
	b, err := scanBeneficiary(tx.QueryRow(ctx, beneficiarySelect+" WHERE id=$1", id))
	if err != nil {
		return Beneficiary{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Beneficiary{}, err
	}
	return b, nil
}
func (s *PostgresStore) GetBeneficiary(ctx context.Context, id string) (Beneficiary, error) {
	b, err := scanBeneficiary(s.pool.QueryRow(ctx, beneficiarySelect+" WHERE id=$1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Beneficiary{}, ErrBeneficiaryNotFound
	}
	return b, err
}
func (s *PostgresStore) ListBeneficiaries(ctx context.Context, merchant, status string, limit, offset int) ([]Beneficiary, error) {
	rows, err := s.pool.Query(ctx, beneficiarySelect+` WHERE ($1='' OR merchant_user_id=$1) AND ($2='' OR status=$2) ORDER BY created_at DESC,id DESC LIMIT $3 OFFSET $4`, merchant, status, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Beneficiary, 0)
	for rows.Next() {
		b, e := scanBeneficiary(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (s *PostgresStore) ListBeneficiaryEvents(ctx context.Context, id string, limit int) ([]BeneficiaryEvent, error) {
	rows, err := s.pool.Query(ctx, `SELECT id,beneficiary_id,event_type,COALESCE(from_status,''),to_status,actor_user_id,COALESCE(verification_method,''),COALESCE(verification_reference,''),correlation_id,created_at::text FROM wallet_merchant_beneficiary_events WHERE beneficiary_id=$1 ORDER BY created_at DESC,id DESC LIMIT $2`, id, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]BeneficiaryEvent, 0)
	for rows.Next() {
		var e BeneficiaryEvent
		if err := rows.Scan(&e.ID, &e.BeneficiaryID, &e.EventType, &e.FromStatus, &e.ToStatus, &e.ActorUserID, &e.VerificationMethod, &e.VerificationReference, &e.CorrelationID, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		var exists bool
		if err = s.pool.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM wallet_merchant_payout_beneficiaries WHERE id=$1)", id).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrBeneficiaryNotFound
		}
	}
	return out, nil
}
