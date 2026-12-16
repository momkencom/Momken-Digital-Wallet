package kyc

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"\n\t"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/evidence"
)

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }

const caseColumns = `id,user_id,document_type,issuing_country,document_expiry_date,document_last4,document_fingerprint,profile_ciphertext,profile_key_version,consent_version,consented_at,status,evidence_reference,evidence_sha256,reason_code,risk_tier,COALESCE(reviewed_by,''),reviewed_at,COALESCE(approved_by,''),approved_at,submitted_at,created_at,updated_at`

func scanCase(row pgx.Row) (Case, error) {
	var c Case
	err := row.Scan(&c.ID, &c.UserID, &c.DocumentType, &c.IssuingCountry, &c.DocumentExpiryDate, &c.DocumentLast4, &c.DocumentFingerprint, &c.ProfileCiphertext, &c.ProfileKeyVersion, &c.ConsentVersion, &c.ConsentedAt, &c.Status, &c.EvidenceReference, &c.EvidenceSHA256, &c.ReasonCode, &c.RiskTier, &c.ReviewedBy, &c.ReviewedAt, &c.ApprovedBy, &c.ApprovedAt, &c.SubmittedAt, &c.CreatedAt, &c.UpdatedAt)
	return c, err
}

func mapWriteError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		if pgErr.Code == "23505" {
			if strings.Contains(pgErr.ConstraintName, "fingerprint") {
				return ErrDuplicateDocument
			}
			if strings.Contains(pgErr.ConstraintName, "pending_case") {
				return ErrActiveCaseExists
			}
		}
		if pgErr.Code == "23514" && pgErr.ConstraintName == "wallet_kyc_case_requires_clean_evidence" {
			return ErrEvidenceRequired
		}
	}
	return err
}

func (s *PostgresStore) ResolveOnboardingContinuation(ctx context.Context, tokenHash string) (string, error) {
	if s == nil || s.pool == nil || len(tokenHash) != 64 {
		return "", ErrKYCUnavailable
	}
	var userID string
	err := s.pool.QueryRow(ctx, `
		SELECT c.user_id
		FROM wallet_onboarding_continuations c
		JOIN wallet_users u ON u.id=c.user_id
		WHERE c.token_hash=$1 AND c.consumed_at IS NULL AND c.revoked_at IS NULL
		  AND c.expires_at>now() AND c.phone_e164=u.phone_e164
		  AND u.role='customer' AND u.status='pending_verification'
		  AND u.phone_verified_at IS NOT NULL
	`, tokenHash).Scan(&userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrInvalidState
	}
	return userID, err
}

func (s *PostgresStore) SubmitOnboardingCase(ctx context.Context, c Case, tokenHash string) (Case, error) {
	return s.submitOnboardingCase(ctx, c, tokenHash, nil)
}

func (s *PostgresStore) SubmitOnboardingCaseWithEvidenceGrant(ctx context.Context, c Case, tokenHash string, grant evidence.UploadGrant) (Case, error) {
	return s.submitOnboardingCase(ctx, c, tokenHash, &grant)
}

func (s *PostgresStore) submitOnboardingCase(ctx context.Context, c Case, tokenHash string, grant *evidence.UploadGrant) (Case, error) {
	if s == nil || s.pool == nil || c.UserID == "" || len(tokenHash) != 64 {
		return Case{}, ErrKYCUnavailable
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil { return Case{}, err }
	defer tx.Rollback(ctx)

	var continuationID, userID, phone, role, status string
	var phoneVerifiedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT c.id,c.user_id,u.phone_e164,u.role,u.status,u.phone_verified_at
		FROM wallet_onboarding_continuations c
		JOIN wallet_users u ON u.id=c.user_id
		WHERE c.token_hash=$1 AND c.consumed_at IS NULL AND c.revoked_at IS NULL
		  AND c.expires_at>now()
		FOR UPDATE OF c,u
	`, tokenHash).Scan(&continuationID,&userID,&phone,&role,&status,&phoneVerifiedAt)
	if errors.Is(err, pgx.ErrNoRows) { return Case{}, ErrInvalidState }
	if err != nil { return Case{}, err }
	if userID != c.UserID || role != "customer" || status != "pending_verification" || phoneVerifiedAt == nil || phone == "" {
		return Case{}, ErrInvalidState
	}
	if grant != nil && (grant.CaseID != c.ID || grant.UserID != c.UserID || grant.TokenHash == "" || grant.ID == "" || grant.ExpiresAt.IsZero()) {
		return Case{}, evidence.ErrInvalidUploadGrant
	}
	if _, err = tx.Exec(ctx, `SELECT set_config('momken.onboarding_continuation_id',$1,true)`, continuationID); err != nil {
		return Case{}, err
	}
	q := `INSERT INTO wallet_kyc_cases(id,user_id,document_type,issuing_country,document_expiry_date,document_last4,document_fingerprint,profile_ciphertext,profile_key_version,consent_version,consented_at,status,submitted_at,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'submitted',$12,$13,$14) RETURNING ` + caseColumns
	stored, err := scanCase(tx.QueryRow(ctx,q,c.ID,c.UserID,c.DocumentType,c.IssuingCountry,c.DocumentExpiryDate,c.DocumentLast4,c.DocumentFingerprint,c.ProfileCiphertext,c.ProfileKeyVersion,c.ConsentVersion,c.ConsentedAt,c.SubmittedAt,c.CreatedAt,c.UpdatedAt))
	if err != nil { return Case{}, mapWriteError(err) }
	if grant != nil {
		_, err = tx.Exec(ctx,`
			INSERT INTO wallet_kyc_evidence_upload_grants(id,token_hash,case_id,user_id,max_uploads,expires_at)
			VALUES($1,$2,$3,$4,$5,$6)
		`, grant.ID, grant.TokenHash, grant.CaseID, grant.UserID, grant.MaxUploads, grant.ExpiresAt)
		if err != nil { return Case{}, err }
	}
	tag, err := tx.Exec(ctx,`UPDATE wallet_onboarding_continuations SET consumed_at=now() WHERE id=$1 AND consumed_at IS NULL AND revoked_at IS NULL AND expires_at>now()`,continuationID)
	if err != nil { return Case{}, err }
	if tag.RowsAffected()!=1 { return Case{}, ErrInvalidState }
	if err=tx.Commit(ctx); err!=nil { return Case{}, err }
	return stored,nil
}

func (s *PostgresStore) SubmitCase(ctx context.Context, c Case) (Case, error) {
	if s == nil || s.pool == nil {
		return Case{}, ErrKYCUnavailable
	}
	q := `INSERT INTO wallet_kyc_cases(id,user_id,document_type,issuing_country,document_expiry_date,document_last4,document_fingerprint,profile_ciphertext,profile_key_version,consent_version,consented_at,status,submitted_at,created_at,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'submitted',$12,$13,$14) RETURNING ` + caseColumns
	stored, err := scanCase(s.pool.QueryRow(ctx, q, c.ID, c.UserID, c.DocumentType, c.IssuingCountry, c.DocumentExpiryDate, c.DocumentLast4, c.DocumentFingerprint, c.ProfileCiphertext, c.ProfileKeyVersion, c.ConsentVersion, c.ConsentedAt, c.SubmittedAt, c.CreatedAt, c.UpdatedAt))
	if err != nil {
		return Case{}, mapWriteError(err)
	}
	return stored, nil
}
func (s *PostgresStore) OwnCase(ctx context.Context, userID string) (Case, error) {
	if s == nil || s.pool == nil {
		return Case{}, ErrKYCUnavailable
	}
	c, err := scanCase(s.pool.QueryRow(ctx, `SELECT `+caseColumns+` FROM wallet_kyc_cases WHERE user_id=$1 ORDER BY created_at DESC,id DESC LIMIT 1`, userID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Case{}, ErrCaseNotFound
	}
	return c, err
}
func (s *PostgresStore) ListCases(ctx context.Context, f ListFilter) ([]Case, error) {
	if s == nil || s.pool == nil {
		return nil, ErrKYCUnavailable
	}
	rows, err := s.pool.Query(ctx, `SELECT `+caseColumns+` FROM wallet_kyc_cases WHERE ($1='' OR status=$1) ORDER BY submitted_at,id LIMIT $2 OFFSET $3`, f.Status, f.Limit, f.Offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Case, 0)
	for rows.Next() {
		c, e := scanCase(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, c)
	}
	return out, rows.Err()
}
func (s *PostgresStore) AdminCase(ctx context.Context, id string) (Case, error) {
	if s == nil || s.pool == nil {
		return Case{}, ErrKYCUnavailable
	}
	c, err := scanCase(s.pool.QueryRow(ctx, `SELECT `+caseColumns+` FROM wallet_kyc_cases WHERE id=$1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Case{}, ErrCaseNotFound
	}
	return c, err
}
func (s *PostgresStore) ReviewCase(ctx context.Context, id, reviewer string, in ReviewRequest) (Case, error) {
	if s == nil || s.pool == nil {
		return Case{}, ErrKYCUnavailable
	}
	status := StatusRejected
	if in.Decision == "verify" {
		status = StatusApprovedPendingChecker
	} else if in.Decision == "needs_update" {
		status = StatusNeedsUpdate
	}
	var c Case
	q := `UPDATE wallet_kyc_cases SET status=$3,reviewed_by=$2,reviewed_at=now(),reason_code=$4,risk_tier=$5,updated_at=now() WHERE id=$1 AND status='submitted' RETURNING ` + caseColumns
	c, err := scanCase(s.pool.QueryRow(ctx, q, id, reviewer, status, in.ReasonCode, in.RiskTier))
	if errors.Is(err, pgx.ErrNoRows) {
		return Case{}, ErrInvalidState
	}
	if err != nil {
		return Case{}, mapWriteError(err)
	}
	return c, nil
}
func (s *PostgresStore) ApproveCase(ctx context.Context, id, checker string) (Case, error) {
	if s == nil || s.pool == nil {
		return Case{}, ErrKYCUnavailable
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Case{}, err
	}
	defer tx.Rollback(ctx)
	var reviewer string
	if err = tx.QueryRow(ctx, `SELECT COALESCE(reviewed_by,'') FROM wallet_kyc_cases WHERE id=$1 AND status='approved_pending_checker' FOR UPDATE`, id).Scan(&reviewer); errors.Is(err, pgx.ErrNoRows) {
		return Case{}, ErrInvalidState
	} else if err != nil {
		return Case{}, err
	}
	if reviewer == checker {
		return Case{}, ErrSelfApproval
	}
	var c Case
	c, err = scanCase(tx.QueryRow(ctx, `UPDATE wallet_kyc_cases SET status='verified',approved_by=$2,approved_at=$3,updated_at=$3 WHERE id=$1 RETURNING `+caseColumns, id, checker, time.Now().UTC()))
	if err != nil {
		return Case{}, err
	}
	if err = tx.Commit(ctx); err != nil {
		return Case{}, err
	}
	return c, nil
}
