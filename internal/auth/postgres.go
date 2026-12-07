package auth

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }
func (s *PostgresStore) CreateUserWithSession(ctx context.Context, u User, session Session) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	var phone *string
	err = tx.QueryRow(ctx, `INSERT INTO wallet_users(id,email,password_hash,role,status,created_at,display_name)
		VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING account_number,phone_e164,phone_verified_at`, u.ID, u.Email, u.PasswordHash, u.Role, u.Status, u.CreatedAt, u.DisplayName).Scan(&u.AccountNumber, &phone, &u.PhoneVerifiedAt)
	if phone != nil {
		u.PhoneE164 = *phone
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "wallet_users_email_lower_unique" {
		return User{}, ErrEmailAlreadyRegistered
	}
	if err != nil {
		return User{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_auth_sessions(token_hash,user_id,expires_at,refresh_token_hash,refresh_expires_at,family_id) VALUES($1,$2,$3,$4,$5,$6)`, session.TokenHash, session.UserID, session.ExpiresAt, session.RefreshTokenHash, session.RefreshExpiresAt, session.FamilyID); err != nil {
		return User{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'auth.register','user',$1)`, u.ID); err != nil {
		return User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, err
	}
	return u, nil
}

func (s *PostgresStore) UserByEmail(ctx context.Context, email string) (User, error) {
	return scanUser(s.pool.QueryRow(ctx, `SELECT id,email,password_hash,role,status,created_at,account_number,phone_e164,phone_verified_at,display_name FROM wallet_users WHERE lower(email)=$1`, email))
}
func (s *PostgresStore) UserByID(ctx context.Context, id string) (User, error) {
	return scanUser(s.pool.QueryRow(ctx, `SELECT id,email,password_hash,role,status,created_at,account_number,phone_e164,phone_verified_at,display_name FROM wallet_users WHERE id=$1`, id))
}
func scanUser(row pgx.Row) (User, error) {
	var u User
	var phone *string
	err := row.Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.Status, &u.CreatedAt, &u.AccountNumber, &phone, &u.PhoneVerifiedAt, &u.DisplayName)
	if phone != nil {
		u.PhoneE164 = *phone
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrInvalidCredentials
	}
	return u, err
}
func (s *PostgresStore) CreateSessionWithAudit(ctx context.Context, session Session, action, targetID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_auth_sessions(token_hash,user_id,expires_at,refresh_token_hash,refresh_expires_at,family_id) VALUES($1,$2,$3,$4,$5,$6)`, session.TokenHash, session.UserID, session.ExpiresAt, session.RefreshTokenHash, session.RefreshExpiresAt, session.FamilyID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,$2,'user',$3)`, session.UserID, action, targetID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *PostgresStore) UpdateDisplayNameWithAudit(ctx context.Context, userID, displayName string) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	var u User
	var phone *string
	err = tx.QueryRow(ctx, `UPDATE wallet_users SET display_name=$2,updated_at=now()
		WHERE id=$1 AND role='customer' AND status='active'
		RETURNING id,email,password_hash,role,status,created_at,account_number,phone_e164,phone_verified_at,display_name`, userID, displayName).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.Status, &u.CreatedAt, &u.AccountNumber, &phone, &u.PhoneVerifiedAt, &u.DisplayName)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrUnauthenticated
	}
	if err != nil {
		return User{}, err
	}
	if phone != nil {
		u.PhoneE164 = *phone
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'customer.profile.updated','user',$1)`, userID); err != nil {
		return User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, err
	}
	return u, nil
}

func (s *PostgresStore) ChangePasswordAndRevokeSessions(ctx context.Context, userID, oldHash, newHash string) error {
	if userID == "" || oldHash == "" || newHash == "" || oldHash == newHash {
		return ErrInvalidInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var storedHash string
	err = tx.QueryRow(ctx, `SELECT password_hash FROM wallet_users WHERE id=$1 AND status='active' FOR UPDATE`, userID).Scan(&storedHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnauthenticated
	}
	if err != nil {
		return err
	}
	if storedHash != oldHash {
		return ErrInvalidCredentials
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_users SET password_hash=$2,updated_at=now() WHERE id=$1`, userID, newHash); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_auth_sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, userID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'auth.password_changed','user',$1)`, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) SessionByTokenHash(ctx context.Context, hash string) (Session, error) {
	var out Session
	err := s.pool.QueryRow(ctx, `SELECT token_hash,user_id,expires_at FROM wallet_auth_sessions WHERE token_hash=$1 AND revoked_at IS NULL`, hash).Scan(&out.TokenHash, &out.UserID, &out.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrUnauthenticated
	}
	return out, err
}
func (s *PostgresStore) SessionByRefreshTokenHash(ctx context.Context, hash string) (Session, error) {
	var out Session
	var revokedAt *time.Time
	err := s.pool.QueryRow(ctx, `SELECT token_hash,user_id,expires_at,refresh_token_hash,refresh_expires_at,family_id,revoked_at
		FROM wallet_auth_sessions
		WHERE refresh_token_hash=$1 AND refresh_expires_at > now()`, hash).
		Scan(&out.TokenHash, &out.UserID, &out.ExpiresAt, &out.RefreshTokenHash, &out.RefreshExpiresAt, &out.FamilyID, &revokedAt)
	out.RevokedAt = revokedAt
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrUnauthenticated
	}
	return out, err
}

func (s *PostgresStore) RotateSessionWithAudit(ctx context.Context, oldRefreshHash string, next Session, userID string) error {
	if len(oldRefreshHash) != 64 || next.UserID != userID || len(next.TokenHash) != 64 || len(next.RefreshTokenHash) != 64 || len(next.FamilyID) != 64 || !next.ExpiresAt.Before(next.RefreshExpiresAt) {
		return ErrUnauthenticated
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var activeUser string
	err = tx.QueryRow(ctx, `SELECT id FROM wallet_users WHERE id=$1 AND status='active' FOR UPDATE`, userID).Scan(&activeUser)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnauthenticated
	}
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `UPDATE wallet_auth_sessions
		SET revoked_at=now(),replaced_by_token_hash=$2
		WHERE refresh_token_hash=$1 AND user_id=$3 AND family_id=$4 AND revoked_at IS NULL AND refresh_expires_at > now()`,
		oldRefreshHash, next.TokenHash, userID, next.FamilyID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrUnauthenticated
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_auth_sessions(token_hash,user_id,expires_at,refresh_token_hash,refresh_expires_at,family_id)
		VALUES($1,$2,$3,$4,$5,$6)`, next.TokenHash, next.UserID, next.ExpiresAt, next.RefreshTokenHash, next.RefreshExpiresAt, next.FamilyID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'auth.refresh','user',$1)`, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) RevokeSessionFamilyWithAudit(ctx context.Context, familyID, userID string) error {
	if len(familyID) != 64 || userID == "" {
		return ErrUnauthenticated
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE wallet_auth_sessions SET revoked_at=now()
		WHERE family_id=$1 AND user_id=$2 AND revoked_at IS NULL`, familyID, userID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'auth.refresh_reuse_detected','user',$1)`, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PostgresStore) RevokeSessionWithAudit(ctx context.Context, hash, userID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE wallet_auth_sessions SET revoked_at=now() WHERE token_hash=$1 AND user_id=$2 AND revoked_at IS NULL`, hash, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrUnauthenticated
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'auth.logout','session',$2)`, userID, hash[:16]); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
