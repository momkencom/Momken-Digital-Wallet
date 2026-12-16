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
	var phone, alternate *string
	var emailArg any = u.Email
	if u.Email == "" {
		emailArg = nil
	}
	err = tx.QueryRow(ctx, `INSERT INTO wallet_users(id,email,password_hash,role,status,created_at,display_name,phone_e164)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8) RETURNING account_number,phone_e164,phone_verified_at,alternate_number`, u.ID, emailArg, u.PasswordHash, u.Role, u.Status, u.CreatedAt, u.DisplayName, nullablePhone(u.PhoneE164)).Scan(&u.AccountNumber, &phone, &u.PhoneVerifiedAt, &alternate)
	if phone != nil {
		u.PhoneE164 = *phone
	}
	if alternate != nil {
		u.AlternateNumber = *alternate
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "wallet_users_email_lower_unique" {
		return User{}, ErrEmailAlreadyRegistered
	}
	if err != nil {
		return User{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_auth_sessions(token_hash,user_id,expires_at,refresh_token_hash,refresh_expires_at,family_id,user_agent,ip_address) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, session.TokenHash, session.UserID, session.ExpiresAt, nullableAuthHash(session.RefreshTokenHash), nullableAuthTime(session.RefreshExpiresAt), nullableAuthHash(session.FamilyID), nullableAuthText(session.UserAgent), nullableAuthText(session.IPAddress)); err != nil {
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

func scanPhoneRegistrationResult(row pgx.Row, u User) (User, error) {
	var phone, alternate *string
	var verifiedAt *time.Time
	err := row.Scan(&u.AccountNumber, &phone, &verifiedAt, &alternate)
	if err != nil {
		return User{}, err
	}
	if phone != nil {
		u.PhoneE164 = *phone
	}
	if verifiedAt != nil {
		u.PhoneVerifiedAt = verifiedAt
	}
	if alternate != nil {
		u.AlternateNumber = *alternate
	}
	return u, nil
}

func nullablePhone(phone string) any {
	if phone == "" {
		return nil
	}
	return phone
}

func (s *PostgresStore) CreatePhoneUserWithSession(ctx context.Context, u User, session Session) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	u, err = scanPhoneRegistrationResult(tx.QueryRow(ctx, `INSERT INTO wallet_users(id,email,password_hash,role,status,created_at,display_name,phone_e164,first_name,second_name,third_name,last_name,gender) VALUES($1,NULL,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) RETURNING account_number,phone_e164,phone_verified_at,alternate_number`, u.ID, u.PasswordHash, u.Role, u.Status, u.CreatedAt, u.DisplayName, u.PhoneE164, nullableAuthText(u.FirstName), nullableAuthText(u.SecondName), nullableAuthText(u.ThirdName), nullableAuthText(u.LastName), nullableAuthText(u.Gender)), u)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "wallet_users_phone_e164_unique" {
		return User{}, ErrPhoneAlreadyRegistered
	}
	if err != nil {
		return User{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_auth_sessions(token_hash,user_id,expires_at,refresh_token_hash,refresh_expires_at,family_id,user_agent,ip_address) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, session.TokenHash, session.UserID, session.ExpiresAt, nullableAuthHash(session.RefreshTokenHash), nullableAuthTime(session.RefreshExpiresAt), nullableAuthHash(session.FamilyID), nullableAuthText(session.UserAgent), nullableAuthText(session.IPAddress)); err != nil {
		return User{}, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'auth.register.phone','user',$1)`, u.ID); err != nil {
		return User{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return User{}, err
	}
	return u, nil
}

func (s *PostgresStore) UserByPhone(ctx context.Context, phone string) (User, error) {
	return scanUser(s.pool.QueryRow(ctx, `SELECT id,email,password_hash,role,status,created_at,account_number,phone_e164,phone_verified_at,display_name,alternate_number,first_name,second_name,third_name,last_name,gender FROM wallet_users WHERE phone_e164=$1`, phone))
}
func (s *PostgresStore) UserByID(ctx context.Context, id string) (User, error) {
	return scanUser(s.pool.QueryRow(ctx, `SELECT id,email,password_hash,role,status,created_at,account_number,phone_e164,phone_verified_at,display_name,alternate_number,first_name,second_name,third_name,last_name,gender FROM wallet_users WHERE id=$1`, id))
}
func scanUser(row pgx.Row) (User, error) {
	var u User
	var phone, alternate, email, firstName, secondName, thirdName, lastName, gender *string
	err := row.Scan(&u.ID, &email, &u.PasswordHash, &u.Role, &u.Status, &u.CreatedAt, &u.AccountNumber, &phone, &u.PhoneVerifiedAt, &u.DisplayName, &alternate, &firstName, &secondName, &thirdName, &lastName, &gender)
	if firstName != nil {
		u.FirstName = *firstName
	}
	if secondName != nil {
		u.SecondName = *secondName
	}
	if thirdName != nil {
		u.ThirdName = *thirdName
	}
	if lastName != nil {
		u.LastName = *lastName
	}
	if gender != nil {
		u.Gender = *gender
	}
	if email != nil {
		u.Email = *email
	}
	if phone != nil {
		u.PhoneE164 = *phone
	}
	if alternate != nil {
		u.AlternateNumber = *alternate
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrInvalidCredentials
	}
	return u, err
}
func nullableAuthText(value string) any {
	if value == "" {
		return nil
	}
	return value
}
func nullableAuthHash(value string) any {
	if value == "" {
		return nil
	}
	return value
}
func nullableAuthTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value
}

func (s *PostgresStore) CreateSessionWithAudit(ctx context.Context, session Session, action, targetID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_auth_sessions(token_hash,user_id,expires_at,refresh_token_hash,refresh_expires_at,family_id,user_agent,ip_address) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, session.TokenHash, session.UserID, session.ExpiresAt, nullableAuthHash(session.RefreshTokenHash), nullableAuthTime(session.RefreshExpiresAt), nullableAuthHash(session.FamilyID), nullableAuthText(session.UserAgent), nullableAuthText(session.IPAddress)); err != nil {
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
	var phone, alternate *string
	err = tx.QueryRow(ctx, `UPDATE wallet_users SET display_name=$2,updated_at=now()
		WHERE id=$1 AND role='customer' AND status='active'
		RETURNING id,COALESCE(email,''),password_hash,role,status,created_at,account_number,phone_e164,phone_verified_at,display_name,alternate_number`, userID, displayName).
		Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.Status, &u.CreatedAt, &u.AccountNumber, &phone, &u.PhoneVerifiedAt, &u.DisplayName, &alternate)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrUnauthenticated
	}
	if err != nil {
		return User{}, err
	}
	if phone != nil {
		u.PhoneE164 = *phone
	}
	if alternate != nil {
		u.AlternateNumber = *alternate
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

func (s *PostgresStore) SetAlternateNumberWithAudit(ctx context.Context, userID, number string) (User, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)
	var existing *string
	err = tx.QueryRow(ctx, `SELECT alternate_number FROM wallet_users WHERE id=$1 AND role='customer' AND status='active' FOR UPDATE`, userID).Scan(&existing)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrUnauthenticated
	}
	if err != nil {
		return User{}, err
	}
	if existing != nil {
		return User{}, ErrAlternateNumberAlreadySet
	}
	var u User
	var phone, alternate *string
	err = tx.QueryRow(ctx, `UPDATE wallet_users SET alternate_number=$2,updated_at=now() WHERE id=$1 AND alternate_number IS NULL RETURNING id,COALESCE(email,''),password_hash,role,status,created_at,account_number,phone_e164,phone_verified_at,display_name,alternate_number`, userID, number).Scan(&u.ID, &u.Email, &u.PasswordHash, &u.Role, &u.Status, &u.CreatedAt, &u.AccountNumber, &phone, &u.PhoneVerifiedAt, &u.DisplayName, &alternate)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "wallet_users_alternate_number_unique" {
		return User{}, ErrAlternateNumberTaken
	}
	if err != nil {
		return User{}, err
	}
	if phone != nil {
		u.PhoneE164 = *phone
	}
	if alternate != nil {
		u.AlternateNumber = *alternate
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'customer.alternate_number.created','user',$1)`, userID); err != nil {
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

func (s *PostgresStore) ResetPasswordAndRevokeSessions(ctx context.Context, userID, phone, newHash string) error {
	if userID == "" || phone == "" || newHash == "" {
		return ErrInvalidInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var lockedUserID string
	err = tx.QueryRow(ctx, `SELECT id FROM wallet_users
		WHERE id=$1 AND phone_e164=$2 AND status='active' AND phone_verified_at IS NOT NULL
		FOR UPDATE`, userID, phone).Scan(&lockedUserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnauthenticated
	}
	if err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_users SET password_hash=$2,updated_at=now() WHERE id=$1`, userID, newHash); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `UPDATE wallet_auth_sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, userID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'auth.password_recovered','user',$1)`, userID); err != nil {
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
func (s *PostgresStore) ActiveSessionsByUser(ctx context.Context, userID string) ([]Session, error) {
	rows, err := s.pool.Query(ctx, `SELECT token_hash,user_id,GREATEST(expires_at,COALESCE(refresh_expires_at,expires_at)),created_at,COALESCE(user_agent,''),COALESCE(ip_address::text,'') FROM wallet_auth_sessions
 WHERE user_id=$1 AND revoked_at IS NULL AND GREATEST(expires_at,COALESCE(refresh_expires_at,expires_at)) > now() ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Session, 0)
	for rows.Next() {
		var item Session
		if err := rows.Scan(&item.TokenHash, &item.UserID, &item.ExpiresAt, &item.CreatedAt, &item.UserAgent, &item.IPAddress); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
func (s *PostgresStore) RevokeOwnedSession(ctx context.Context, hash, userID string) error {
	if len(hash) != 64 || userID == "" {
		return ErrUnauthenticated
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE wallet_auth_sessions SET revoked_at=now()
 WHERE token_hash=$1 AND user_id=$2 AND revoked_at IS NULL AND GREATEST(expires_at,COALESCE(refresh_expires_at,expires_at)) > now()`, hash, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrUnauthenticated
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
 VALUES($1,'auth.session.revoked','session',$2)`, userID, hash[:16]); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (s *PostgresStore) HasKnownDevice(ctx context.Context, userID, userAgent string) (bool, error) {
	if userID == "" || userAgent == "" {
		return false, nil
	}
	var exists bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_auth_sessions WHERE user_id=$1 AND user_agent=$2)`, userID, userAgent).Scan(&exists)
	return exists, err
}

func (s *PostgresStore) RevokeOtherSessionsWithAudit(ctx context.Context, userID, currentHash string) (int64, error) {
	if userID == "" || len(currentHash) != 64 {
		return 0, ErrUnauthenticated
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE wallet_auth_sessions SET revoked_at=now() WHERE user_id=$1 AND token_hash<>$2 AND revoked_at IS NULL`, userID, currentHash)
	if err != nil {
		return 0, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'auth.sessions.others_revoked','session',$2)`, userID, currentHash[:16]); err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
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
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_auth_sessions(token_hash,user_id,expires_at,refresh_token_hash,refresh_expires_at,family_id,user_agent,ip_address)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, next.TokenHash, next.UserID, next.ExpiresAt, next.RefreshTokenHash, next.RefreshExpiresAt, next.FamilyID, nullableAuthText(next.UserAgent), nullableAuthText(next.IPAddress)); err != nil {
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

func (s *PostgresStore) RevokeAllSessionsWithAudit(ctx context.Context, userID string) error {
	if userID == "" {
		return ErrUnauthenticated
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE wallet_auth_sessions SET revoked_at=now() WHERE user_id=$1 AND revoked_at IS NULL`, userID); err != nil {
		return err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'auth.logout_all','user',$1)`, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}


// ResolvePreAuthPhone distinguishes an unknown phone from database failures;
// it does not create or mutate any account during the login flow.

func (s *PostgresStore) CreateProvisionalPhoneUser(ctx context.Context, u User, continuationID, tokenHash string, createdAt, expiresAt time.Time) (User, error) {
	if s == nil || s.pool == nil || u.ID == "" || u.PhoneE164 == "" ||
		u.Role != "customer" || u.Status != "pending_verification" ||
		continuationID == "" || len(tokenHash) != 64 || !expiresAt.After(createdAt) {
		return User{}, ErrInvalidInput
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback(ctx)

	u, err = scanPhoneRegistrationResult(tx.QueryRow(ctx, `
		INSERT INTO wallet_users(id,email,password_hash,role,status,created_at,display_name,phone_e164,phone_verified_at)
		VALUES($1,NULL,$2,'customer','pending_verification',$3,'',$4,$3)
		RETURNING account_number,phone_e164,phone_verified_at,alternate_number
	`, u.ID, u.PasswordHash, createdAt, u.PhoneE164), u)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "wallet_users_phone_e164_unique" {
		return User{}, ErrPhoneAlreadyRegistered
	}
	if err != nil {
		return User{}, err
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO wallet_onboarding_continuations(id,user_id,phone_e164,token_hash,created_at,expires_at)
		VALUES($1,$2,$3,$4,$5,$6)
	`, continuationID, u.ID, u.PhoneE164, tokenHash, createdAt, expiresAt); err != nil {
		return User{}, err
	}
	if _, err = tx.Exec(ctx, `
		INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'auth.phone_preauth.onboarding_started','user',$1)
	`, u.ID); err != nil {
		return User{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return User{}, err
	}
	return u, nil
}

func (s *PostgresStore) RefreshProvisionalPhoneContinuation(ctx context.Context, userID, phone, continuationID, tokenHash string, createdAt, expiresAt time.Time) error {
	if s==nil || s.pool==nil || userID=="" || phone=="" || continuationID=="" ||
		len(tokenHash)!=64 || !expiresAt.After(createdAt) {
		return ErrInvalidInput
	}
	tx,err:=s.pool.Begin(ctx)
	if err!=nil{return err}
	defer tx.Rollback(ctx)
	var savedPhone,role,status string
	var verifiedAt *time.Time
	err=tx.QueryRow(ctx,`
		SELECT phone_e164,role,status,phone_verified_at
		FROM wallet_users WHERE id=$1 FOR UPDATE
	`,userID).Scan(&savedPhone,&role,&status,&verifiedAt)
	if errors.Is(err,pgx.ErrNoRows) {
		return ErrInvalidCredentials
	}
	if err!=nil{return err}
	if savedPhone!=phone || role!="customer" || status!="pending_verification" || verifiedAt==nil {
		return ErrInvalidCredentials
	}
	if _,err=tx.Exec(ctx,`
		UPDATE wallet_onboarding_continuations SET revoked_at=$2
		WHERE user_id=$1 AND consumed_at IS NULL AND revoked_at IS NULL
	`,userID,createdAt);err!=nil{return err}
	if _,err=tx.Exec(ctx,`
		INSERT INTO wallet_onboarding_continuations(id,user_id,phone_e164,token_hash,created_at,expires_at)
		VALUES($1,$2,$3,$4,$5,$6)
	`,continuationID,userID,phone,tokenHash,createdAt,expiresAt);err!=nil{return err}
	if _,err=tx.Exec(ctx,`
		INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
		VALUES($1,'auth.phone_preauth.onboarding_continuation_renewed','user',$1)
	`,userID);err!=nil{return err}
	return tx.Commit(ctx)
}

func (s *PostgresStore) ResolvePreAuthPhone(ctx context.Context, phone string) (User, bool, error) {
	user, err := scanUser(s.pool.QueryRow(ctx, `SELECT id,email,password_hash,role,status,created_at,account_number,phone_e164,phone_verified_at,display_name,alternate_number,first_name,second_name,third_name,last_name,gender FROM wallet_users WHERE phone_e164=$1`, phone))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, false, nil
	}
	if err != nil {
		return User{}, false, err
	}
	return user, true, nil
}
