package phoneverification

import (
	"context"
	"crypto/subtle"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }

func (s *PostgresStore) CreateChallenge(ctx context.Context, c Challenge) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "user:"+c.UserID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "phone:"+c.Phone); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM wallet_phone_otp_challenges WHERE created_at < $1::timestamptz - interval '30 days'`, c.CreatedAt); err != nil {
		return err
	}
	var dailyUser, dailyPhone int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM wallet_phone_otp_challenges WHERE user_id=$1 AND created_at>$2::timestamptz - interval '24 hours'`, c.UserID, c.CreatedAt).Scan(&dailyUser); err != nil {
		return err
	}
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM wallet_phone_otp_challenges WHERE phone_e164=$1 AND created_at>$2::timestamptz - interval '24 hours'`, c.Phone, c.CreatedAt).Scan(&dailyPhone); err != nil {
		return err
	}
	if dailyUser >= 10 || dailyPhone >= 5 {
		return ErrRateLimited
	}
	var recent bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_phone_otp_challenges WHERE user_id=$1 AND phone_e164=$2 AND created_at > $3::timestamptz - interval '60 seconds')`, c.UserID, c.Phone, c.CreatedAt).Scan(&recent); err != nil {
		return err
	}
	if recent {
		return ErrRateLimited
	}
	if c.Purpose == PurposeLogin {
		var eligible bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_users WHERE id=$1 AND phone_e164=$2 AND phone_verified_at IS NOT NULL AND role IN ('customer','merchant','agent','operations','admin') AND status='active')`, c.UserID, c.Phone).Scan(&eligible); err != nil {
			return err
		}
		if !eligible {
			return ErrInvalidCode
		}
	} else if c.Purpose == PurposePasswordRecovery {
		var eligible bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_users WHERE id=$1 AND phone_e164=$2 AND phone_verified_at IS NOT NULL AND status='active')`, c.UserID, c.Phone).Scan(&eligible); err != nil {
			return err
		}
		if !eligible {
			return ErrInvalidCode
		}
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_phone_otp_challenges SET status='locked',consumed_at=$4,updated_at=$4
		WHERE user_id=$1 AND phone_e164=$2 AND purpose=$3 AND consumed_at IS NULL AND status IN ('sending','accepted','unknown')`, c.UserID, c.Phone, c.Purpose, c.CreatedAt); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO wallet_phone_otp_challenges(id,user_id,phone_e164,purpose,code_hash,status,created_at,expires_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, c.ID, c.UserID, c.Phone, c.Purpose, c.CodeHash, c.Status, c.CreatedAt, c.ExpiresAt)
	if err != nil {
		return err
	}
	action := "auth.phone.otp.requested"
	if c.Purpose == PurposeLogin {
		action = "auth.phone.login.otp.requested"
	} else if c.Purpose == PurposePasswordRecovery {
		action = "auth.password_recovery.otp.requested"
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id)
		VALUES($1,$2,'phone_otp_challenge',$3,$3)`, c.UserID, action, c.ID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) MarkAccepted(ctx context.Context, id, messageID string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE wallet_phone_otp_challenges SET status='accepted',provider_message_id=$2,updated_at=now() WHERE id=$1 AND status='sending'`, id, messageID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return pgx.ErrNoRows
	}
	return nil
}
func (s *PostgresStore) MarkFailed(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `UPDATE wallet_phone_otp_challenges SET status='failed',updated_at=now() WHERE id=$1 AND status='sending'`, id)
	return err
}

func (s *PostgresStore) MarkUnknown(ctx context.Context, id, messageID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE wallet_phone_otp_challenges SET status='unknown',provider_message_id=COALESCE(NULLIF($2,''),provider_message_id),updated_at=now() WHERE id=$1 AND status='sending'`, id, messageID)
	return err
}

func (s *PostgresStore) VerifyChallenge(ctx context.Context, challengeID, userID, phone, purpose, codeHash string, now time.Time) error {
	if challengeID == "" || userID == "" || (purpose != PurposePhoneVerification && purpose != PurposeLogin && purpose != PurposePasswordRecovery) {
		return ErrInvalidCode
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var id, storedHash, currentStatus string
	var attempts int
	err = tx.QueryRow(ctx, `SELECT id,code_hash,attempts,status FROM wallet_phone_otp_challenges
		WHERE id=$1 AND user_id=$2 AND phone_e164=$3 AND purpose=$4 AND status='accepted' AND consumed_at IS NULL AND expires_at>$5 AND attempts<5
		FOR UPDATE`, challengeID, userID, phone, purpose, now).Scan(&id, &storedHash, &attempts, &currentStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrInvalidCode
	}
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(storedHash), []byte(codeHash)) != 1 {
		attempts++
		status := currentStatus
		if attempts >= 5 {
			status = "locked"
		}
		if _, err = tx.Exec(ctx, `UPDATE wallet_phone_otp_challenges SET attempts=$2,status=$3,updated_at=now() WHERE id=$1`, id, attempts, status); err != nil {
			return err
		}
		if err = tx.Commit(ctx); err != nil {
			return err
		}
		return ErrInvalidCode
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_phone_otp_challenges SET attempts=attempts+1,consumed_at=$2,status='verified',updated_at=now() WHERE id=$1`, id, now); err != nil {
		return err
	}
	auditAction := "auth.phone.verified"
	if purpose == PurposePhoneVerification {
		var alreadyUsed bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_users WHERE phone_e164=$1 AND id<>$2)`, phone, userID).Scan(&alreadyUsed); err != nil {
			return err
		}
		if alreadyUsed {
			if _, err = tx.Exec(ctx, `UPDATE wallet_phone_otp_challenges SET status='locked',consumed_at=$2,updated_at=now() WHERE id=$1`, id, now); err != nil {
				return err
			}
			if err = tx.Commit(ctx); err != nil {
				return err
			}
			return ErrPhoneAlreadyInUse
		}
		var role, previousStatus string
		if err = tx.QueryRow(ctx, `SELECT role,status FROM wallet_users WHERE id=$1 FOR UPDATE`, userID).Scan(&role, &previousStatus); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE wallet_users SET phone_e164=$2,phone_verified_at=$3,status=CASE WHEN status='pending_verification' AND role<>'customer' THEN 'active' ELSE status END WHERE id=$1`, userID, phone, now)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return ErrPhoneAlreadyInUse
		}
		if err != nil {
			return err
		}
		if (role == "merchant" || role == "agent" || role == "operations" || role == "admin") && previousStatus == "pending_verification" {
			if _, err = tx.Exec(ctx, `UPDATE wallet_auth_sessions SET revoked_at=$2 WHERE user_id=$1 AND refresh_token_hash IS NULL AND revoked_at IS NULL`, userID, now); err != nil {
				return err
			}
		}
	} else if purpose == PurposeLogin {
		var eligible bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_users WHERE id=$1 AND phone_e164=$2 AND phone_verified_at IS NOT NULL AND role IN ('customer','merchant','agent','operations','admin') AND status='active')`, userID, phone).Scan(&eligible); err != nil {
			return err
		}
		if !eligible {
			return ErrInvalidCode
		}
		auditAction = "auth.phone.login.verified"
	} else {
		var eligible bool
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_users WHERE id=$1 AND phone_e164=$2 AND phone_verified_at IS NOT NULL AND status='active')`, userID, phone).Scan(&eligible); err != nil {
			return err
		}
		if !eligible {
			return ErrInvalidCode
		}
		auditAction = "auth.password_recovery.otp.verified"
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,correlation_id)
		VALUES($1,$2,'user',$1,$3)`, userID, auditAction, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}


// CreatePreAuthChallenge persists a challenge without a wallet user foreign key.
// Per-phone advisory locking makes resend and daily limits race-safe.
func (s *PostgresStore) CreatePreAuthChallenge(ctx context.Context, c PreAuthChallenge) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil { return err }
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1,0))`, "preauth-phone:"+c.Phone); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `DELETE FROM wallet_phone_pre_auth_challenges WHERE created_at < $1::timestamptz - interval '30 days'`, c.CreatedAt); err != nil {
		return err
	}
	var daily int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM wallet_phone_pre_auth_challenges WHERE phone_e164=$1 AND created_at>$2::timestamptz - interval '24 hours'`, c.Phone, c.CreatedAt).Scan(&daily); err != nil {
		return err
	}
	if daily >= 5 { return ErrRateLimited }
	var recent bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_phone_pre_auth_challenges WHERE phone_e164=$1 AND created_at>$2::timestamptz - interval '60 seconds')`, c.Phone, c.CreatedAt).Scan(&recent); err != nil {
		return err
	}
	if recent { return ErrRateLimited }
	if _, err = tx.Exec(ctx, `UPDATE wallet_phone_pre_auth_challenges
		SET status='locked',consumed_at=$2,updated_at=$2
		WHERE phone_e164=$1 AND consumed_at IS NULL AND status IN ('sending','accepted','unknown')`, c.Phone, c.CreatedAt); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO wallet_phone_pre_auth_challenges(id,phone_e164,purpose,code_hash,status,created_at,expires_at)
		VALUES($1,$2,'pre_auth_login',$3,$4,$5,$6)`, c.ID, c.Phone, c.CodeHash, c.Status, c.CreatedAt, c.ExpiresAt)
	if err != nil { return err }
	return tx.Commit(ctx)
}

func (s *PostgresStore) MarkPreAuthAccepted(ctx context.Context, id, messageID string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE wallet_phone_pre_auth_challenges SET status='accepted',provider_message_id=$2,updated_at=now() WHERE id=$1 AND status='sending'`, id, messageID)
	if err != nil { return err }
	if tag.RowsAffected()!=1 { return pgx.ErrNoRows }
	return nil
}
func (s *PostgresStore) MarkPreAuthFailed(ctx context.Context, id string) error {
	_, err := s.pool.Exec(ctx, `UPDATE wallet_phone_pre_auth_challenges SET status='failed',updated_at=now() WHERE id=$1 AND status='sending'`, id)
	return err
}
func (s *PostgresStore) MarkPreAuthUnknown(ctx context.Context, id, messageID string) error {
	_, err := s.pool.Exec(ctx, `UPDATE wallet_phone_pre_auth_challenges SET status='unknown',provider_message_id=COALESCE(NULLIF($2,''),provider_message_id),updated_at=now() WHERE id=$1 AND status='sending'`, id, messageID)
	return err
}

// VerifyPreAuthChallenge locks and consumes the challenge in one transaction.
// The attempt counter and status transition prevent parallel guessing/replay.
func (s *PostgresStore) VerifyPreAuthChallenge(ctx context.Context, challengeID, phone, codeHash string, now time.Time) error {
	if challengeID=="" || phone=="" { return ErrInvalidCode }
	tx, err := s.pool.Begin(ctx)
	if err != nil { return err }
	defer tx.Rollback(ctx)
	var id, storedHash, status string
	var attempts int
	err = tx.QueryRow(ctx, `SELECT id,code_hash,attempts,status FROM wallet_phone_pre_auth_challenges
		WHERE id=$1 AND phone_e164=$2 AND purpose='pre_auth_login' AND status='accepted'
		AND consumed_at IS NULL AND expires_at>$3 AND attempts<5 FOR UPDATE`, challengeID, phone, now).
		Scan(&id,&storedHash,&attempts,&status)
	if errors.Is(err,pgx.ErrNoRows) { return ErrInvalidCode }
	if err!=nil { return err }
	if subtle.ConstantTimeCompare([]byte(storedHash),[]byte(codeHash))!=1 {
		attempts++
		nextStatus:=status
		if attempts>=5 { nextStatus="locked" }
		if _,err=tx.Exec(ctx,`UPDATE wallet_phone_pre_auth_challenges SET attempts=$2,status=$3,updated_at=now() WHERE id=$1`,id,attempts,nextStatus);err!=nil{return err}
		if err=tx.Commit(ctx);err!=nil{return err}
		return ErrInvalidCode
	}
	if _,err=tx.Exec(ctx,`UPDATE wallet_phone_pre_auth_challenges SET attempts=attempts+1,consumed_at=$2,status='verified',updated_at=now() WHERE id=$1`,id,now);err!=nil{return err}
	return tx.Commit(ctx)
}
