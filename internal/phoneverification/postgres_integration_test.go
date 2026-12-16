package phoneverification

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// This test only runs against an explicitly supplied disposable PostgreSQL DB.
func TestPostgresOTPChallengeIsBoundToPurposeAndChallengeID(t *testing.T) {
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL OTP integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to isolated database: %v", err)
	}
	schema := fmt.Sprintf("wallet_otp_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		_ = admin.Close(context.Background())
		t.Fatalf("create isolated schema: %v", err)
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_, _ = admin.Exec(cleanup, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		_ = admin.Close(cleanup)
	}()
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 2
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ddl := "CREATE TABLE wallet_users (id TEXT PRIMARY KEY, phone_e164 TEXT, phone_verified_at TIMESTAMPTZ, role TEXT NOT NULL, status TEXT NOT NULL);" +
		"CREATE TABLE wallet_security_audit (actor_user_id TEXT, action TEXT NOT NULL, target_type TEXT NOT NULL, target_id TEXT NOT NULL, correlation_id TEXT NOT NULL DEFAULT '');" +
		"CREATE TABLE wallet_auth_sessions (token_hash CHAR(64) PRIMARY KEY, user_id TEXT NOT NULL, expires_at TIMESTAMPTZ NOT NULL, refresh_token_hash CHAR(64), refresh_expires_at TIMESTAMPTZ, family_id CHAR(64), revoked_at TIMESTAMPTZ);" +
		"CREATE TABLE wallet_phone_otp_challenges (id TEXT PRIMARY KEY, user_id TEXT NOT NULL REFERENCES wallet_users(id), phone_e164 TEXT NOT NULL, purpose TEXT NOT NULL CHECK (purpose IN ('phone_verification','login','password_recovery')), code_hash CHAR(64) NOT NULL, status TEXT NOT NULL, provider_message_id TEXT, attempts SMALLINT NOT NULL DEFAULT 0, created_at TIMESTAMPTZ NOT NULL, updated_at TIMESTAMPTZ NOT NULL DEFAULT now(), expires_at TIMESTAMPTZ NOT NULL, consumed_at TIMESTAMPTZ);"
	if _, err := pool.Exec(ctx, ddl); err != nil {
		t.Fatalf("create isolated OTP tables: %v", err)
	}
	now := time.Now().UTC()
	phone := "+967777454765"
	if _, err := pool.Exec(ctx, "INSERT INTO wallet_users(id,phone_e164,phone_verified_at,role,status) VALUES('customer-1',$1,$2,'customer','active')", phone, now); err != nil {
		t.Fatal(err)
	}
	items := []struct{ id, purpose, hash string }{
		{"login-challenge", PurposeLogin, "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{"verify-challenge", PurposePhoneVerification, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"},
	}
	for _, item := range items {
		_, err := pool.Exec(ctx, "INSERT INTO wallet_phone_otp_challenges(id,user_id,phone_e164,purpose,code_hash,status,created_at,expires_at) VALUES($1,'customer-1',$2,$3,$4,'accepted',$5,$6)", item.id, phone, item.purpose, item.hash, now, now.Add(CodeTTL))
		if err != nil {
			t.Fatal(err)
		}
	}
	store := NewPostgresStore(pool)
	loginHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	// Challenges whose provider acceptance is not confirmed must never verify.
	for _, status := range []string{StatusSending, StatusUnknown, StatusFailed} {
		id := "unconfirmed-" + status
		if _, err := pool.Exec(ctx, "INSERT INTO wallet_phone_otp_challenges(id,user_id,phone_e164,purpose,code_hash,status,created_at,expires_at) VALUES($1,'customer-1',$2,$3,$4,$5,$6,$7)", id, phone, PurposeLogin, loginHash, status, now, now.Add(CodeTTL)); err != nil {
			t.Fatal(err)
		}
		if err := store.VerifyChallenge(ctx, id, "customer-1", phone, PurposeLogin, loginHash, now); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("challenge in %s state must not verify: %v", status, err)
		}
	}
	if err := store.VerifyChallenge(ctx, "login-challenge", "customer-1", phone, PurposePhoneVerification, loginHash, now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("login challenge must not verify a phone-change operation: %v", err)
	}
	var attempts int
	var consumed *time.Time
	if err := pool.QueryRow(ctx, "SELECT attempts,consumed_at FROM wallet_phone_otp_challenges WHERE id='login-challenge'").Scan(&attempts, &consumed); err != nil {
		t.Fatal(err)
	}
	if attempts != 0 || consumed != nil {
		t.Fatalf("wrong-purpose attempt must not consume or count against challenge: attempts=%d consumed=%v", attempts, consumed)
	}
	if err := store.VerifyChallenge(ctx, "login-challenge", "customer-1", phone, PurposeLogin, loginHash, now); err != nil {
		t.Fatalf("valid login challenge rejected: %v", err)
	}
	if err := store.VerifyChallenge(ctx, "login-challenge", "customer-1", phone, PurposeLogin, loginHash, now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("consumed challenge must not be reusable: %v", err)
	}
	if err := store.VerifyChallenge(ctx, "verify-challenge", "customer-1", phone, PurposeLogin, loginHash, now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("challenge ID mismatch must be rejected: %v", err)
	}

	pendingPhone := "+967777454766"
	if _, err := pool.Exec(ctx, "INSERT INTO wallet_users(id,role,status) VALUES('pending-customer','customer','pending_verification')"); err != nil {
		t.Fatal(err)
	}
	pendingHash := "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
	if _, err := pool.Exec(ctx, "INSERT INTO wallet_phone_otp_challenges(id,user_id,phone_e164,purpose,code_hash,status,created_at,expires_at) VALUES('registration-verify','pending-customer',$1,$2,$3,'accepted',$4,$5)", pendingPhone, PurposePhoneVerification, pendingHash, now, now.Add(CodeTTL)); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyChallenge(ctx, "registration-verify", "pending-customer", pendingPhone, PurposePhoneVerification, pendingHash, now); err != nil {
		t.Fatalf("valid registration phone challenge rejected: %v", err)
	}
	var accountStatus, savedPhone string
	var verifiedAt *time.Time
	if err := pool.QueryRow(ctx, "SELECT status,phone_e164,phone_verified_at FROM wallet_users WHERE id='pending-customer'").Scan(&accountStatus, &savedPhone, &verifiedAt); err != nil {
		t.Fatal(err)
	}
	if accountStatus != "pending_verification" || savedPhone != pendingPhone || verifiedAt == nil {
		t.Fatalf("successful OTP must verify the pending customer's phone without activating the account: status=%s phone=%s verified=%v", accountStatus, savedPhone, verifiedAt)
	}

	pendingStaffPhone := "+967777454769"
	if _, err := pool.Exec(ctx, "INSERT INTO wallet_users(id,role,status) VALUES('pending-admin','admin','pending_verification')"); err != nil {
		t.Fatal(err)
	}
	restrictedTokenHash := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if _, err := pool.Exec(ctx, "INSERT INTO wallet_auth_sessions(token_hash,user_id,expires_at) VALUES($1,'pending-admin',$2)", restrictedTokenHash, now.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	staffEnrollment := Challenge{ID: "staff-enrollment", UserID: "pending-admin", Phone: pendingStaffPhone, Purpose: PurposePhoneVerification, CodeHash: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Status: StatusSending, CreatedAt: now.Add(90 * time.Minute), ExpiresAt: now.Add(90*time.Minute + CodeTTL)}
	if err := store.CreateChallenge(ctx, staffEnrollment); err != nil {
		t.Fatalf("create staff enrollment OTP: %v", err)
	}
	if err := store.MarkAccepted(ctx, staffEnrollment.ID, "staff-wa"); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyChallenge(ctx, staffEnrollment.ID, "pending-admin", pendingStaffPhone, PurposePhoneVerification, staffEnrollment.CodeHash, staffEnrollment.CreatedAt); err != nil {
		t.Fatalf("staff phone enrollment OTP rejected: %v", err)
	}
	var staffStatus, enrolledPhone string
	var staffVerified, restrictedRevoked *time.Time
	if err := pool.QueryRow(ctx, "SELECT status,phone_e164,phone_verified_at FROM wallet_users WHERE id='pending-admin'").Scan(&staffStatus, &enrolledPhone, &staffVerified); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, "SELECT revoked_at FROM wallet_auth_sessions WHERE token_hash=$1", restrictedTokenHash).Scan(&restrictedRevoked); err != nil {
		t.Fatal(err)
	}
	if staffStatus != "active" || enrolledPhone != pendingStaffPhone || staffVerified == nil || restrictedRevoked == nil {
		t.Fatalf("staff phone enrollment must activate account and revoke restricted token: status=%s phone=%s verified=%v revoked=%v", staffStatus, enrolledPhone, staffVerified, restrictedRevoked)
	}

	staffPhone := "+967777454768"
	if _, err := pool.Exec(ctx, "INSERT INTO wallet_users(id,phone_e164,phone_verified_at,role,status) VALUES('staff-admin',$1,$2,'admin','active')", staffPhone, now); err != nil {
		t.Fatal(err)
	}
	staffLogin := Challenge{ID: "staff-login", UserID: "staff-admin", Phone: staffPhone, Purpose: PurposeLogin, CodeHash: "ffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffffff", Status: StatusSending, CreatedAt: now.Add(2 * time.Hour), ExpiresAt: now.Add(2*time.Hour + CodeTTL)}
	if err := store.CreateChallenge(ctx, staffLogin); err != nil {
		t.Fatalf("verified staff must be able to start MFA login: %v", err)
	}
	if err := store.MarkAccepted(ctx, staffLogin.ID, "staff-login-wa"); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyChallenge(ctx, staffLogin.ID, staffLogin.UserID, staffPhone, PurposeLogin, staffLogin.CodeHash, staffLogin.CreatedAt); err != nil {
		t.Fatalf("verified staff login OTP rejected: %v", err)
	}
	recovery := Challenge{ID: "password-recovery", UserID: "staff-admin", Phone: staffPhone, Purpose: PurposePasswordRecovery, CodeHash: "9999999999999999999999999999999999999999999999999999999999999999", Status: StatusSending, CreatedAt: now.Add(3 * time.Hour), ExpiresAt: now.Add(3*time.Hour + CodeTTL)}
	if err := store.CreateChallenge(ctx, recovery); err != nil {
		t.Fatalf("verified staff must be able to request password recovery: %v", err)
	}
	if err := store.MarkAccepted(ctx, recovery.ID, "recovery-wa"); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyChallenge(ctx, recovery.ID, recovery.UserID, staffPhone, PurposeLogin, recovery.CodeHash, recovery.CreatedAt); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("password recovery OTP must not authenticate a login: %v", err)
	}
	if err := store.VerifyChallenge(ctx, recovery.ID, recovery.UserID, staffPhone, PurposePasswordRecovery, recovery.CodeHash, recovery.CreatedAt); err != nil {
		t.Fatalf("password recovery OTP rejected for its own purpose: %v", err)
	}

	resendPhone := "+967777454767"
	if _, err := pool.Exec(ctx, "INSERT INTO wallet_users(id,phone_e164,phone_verified_at,role,status) VALUES('resend-customer',$1,$2,'customer','active')", resendPhone, now); err != nil {
		t.Fatal(err)
	}
	firstCreated := now.Add(time.Hour)
	secondCreated := firstCreated.Add(2 * time.Minute)
	firstChallenge := Challenge{ID: "resend-old", UserID: "resend-customer", Phone: resendPhone, Purpose: PurposeLogin, CodeHash: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd", Status: StatusSending, CreatedAt: firstCreated, ExpiresAt: firstCreated.Add(CodeTTL)}
	if err := store.CreateChallenge(ctx, firstChallenge); err != nil {
		t.Fatalf("create first resend challenge: %v", err)
	}
	if err := store.MarkAccepted(ctx, firstChallenge.ID, "wa-first"); err != nil {
		t.Fatal(err)
	}
	secondChallenge := Challenge{ID: "resend-new", UserID: "resend-customer", Phone: resendPhone, Purpose: PurposeLogin, CodeHash: "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee", Status: StatusSending, CreatedAt: secondCreated, ExpiresAt: secondCreated.Add(CodeTTL)}
	if err := store.CreateChallenge(ctx, secondChallenge); err != nil {
		t.Fatalf("create replacement challenge: %v", err)
	}
	if err := store.MarkAccepted(ctx, secondChallenge.ID, "wa-second"); err != nil {
		t.Fatal(err)
	}
	var previousStatus string
	var previousConsumed *time.Time
	if err := pool.QueryRow(ctx, "SELECT status,consumed_at FROM wallet_phone_otp_challenges WHERE id='resend-old'").Scan(&previousStatus, &previousConsumed); err != nil {
		t.Fatal(err)
	}
	if previousStatus != "locked" || previousConsumed == nil {
		t.Fatalf("new challenge must invalidate the previous one: status=%s consumed=%v", previousStatus, previousConsumed)
	}
	if err := store.VerifyChallenge(ctx, "resend-old", "resend-customer", resendPhone, PurposeLogin, firstChallenge.CodeHash, secondCreated); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("superseded OTP must not remain usable: %v", err)
	}
	if err := store.VerifyChallenge(ctx, "resend-new", "resend-customer", resendPhone, PurposeLogin, secondChallenge.CodeHash, secondCreated); err != nil {
		t.Fatalf("latest OTP should remain verifiable: %v", err)
	}

	// Five incorrect guesses lock the challenge; even the correct code is
	// rejected afterward. Each attempt is committed atomically by PostgreSQL.
	attemptPhone := "+967777454770"
	if _, err := pool.Exec(ctx, "INSERT INTO wallet_users(id,phone_e164,phone_verified_at,role,status) VALUES('attempt-customer',$1,$2,'customer','active')", attemptPhone, now); err != nil {
		t.Fatal(err)
	}
	attemptChallenge := Challenge{ID: "attempt-limit", UserID: "attempt-customer", Phone: attemptPhone, Purpose: PurposeLogin, CodeHash: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Status: StatusSending, CreatedAt: now, ExpiresAt: now.Add(CodeTTL)}
	if err := store.CreateChallenge(ctx, attemptChallenge); err != nil {
		t.Fatalf("create attempt-limit challenge: %v", err)
	}
	if err := store.MarkAccepted(ctx, attemptChallenge.ID, "wa-attempt"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := store.VerifyChallenge(ctx, attemptChallenge.ID, attemptChallenge.UserID, attemptPhone, PurposeLogin, "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", now); !errors.Is(err, ErrInvalidCode) {
			t.Fatalf("wrong OTP attempt %d should be rejected, got %v", i+1, err)
		}
	}
	var attemptCount int
	var attemptStatus string
	if err := pool.QueryRow(ctx, "SELECT attempts,status FROM wallet_phone_otp_challenges WHERE id=$1", attemptChallenge.ID).Scan(&attemptCount, &attemptStatus); err != nil {
		t.Fatal(err)
	}
	if attemptCount != 5 || attemptStatus != "locked" {
		t.Fatalf("fifth invalid attempt must lock challenge: attempts=%d status=%s", attemptCount, attemptStatus)
	}
	if err := store.VerifyChallenge(ctx, attemptChallenge.ID, attemptChallenge.UserID, attemptPhone, PurposeLogin, attemptChallenge.CodeHash, now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("correct OTP must not bypass attempt lock: %v", err)
	}

	expiredPhone := "+967777454771"
	if _, err := pool.Exec(ctx, "INSERT INTO wallet_users(id,phone_e164,phone_verified_at,role,status) VALUES('expired-customer',$1,$2,'customer','active')", expiredPhone, now); err != nil {
		t.Fatal(err)
	}
	expiredChallenge := Challenge{ID: "expired-otp", UserID: "expired-customer", Phone: expiredPhone, Purpose: PurposeLogin, CodeHash: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc", Status: StatusAccepted, CreatedAt: now.Add(-2 * CodeTTL), ExpiresAt: now.Add(-CodeTTL)}
	if _, err := pool.Exec(ctx, "INSERT INTO wallet_phone_otp_challenges(id,user_id,phone_e164,purpose,code_hash,status,created_at,expires_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", expiredChallenge.ID, expiredChallenge.UserID, expiredChallenge.Phone, expiredChallenge.Purpose, expiredChallenge.CodeHash, expiredChallenge.Status, expiredChallenge.CreatedAt, expiredChallenge.ExpiresAt); err != nil {
		t.Fatal(err)
	}
	if err := store.VerifyChallenge(ctx, expiredChallenge.ID, expiredChallenge.UserID, expiredPhone, PurposeLogin, expiredChallenge.CodeHash, now); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("expired OTP must be rejected even with the correct code: %v", err)
	}
	var expiredConsumed *time.Time
	if err := pool.QueryRow(ctx, "SELECT consumed_at FROM wallet_phone_otp_challenges WHERE id=$1", expiredChallenge.ID).Scan(&expiredConsumed); err != nil {
		t.Fatal(err)
	}
	if expiredConsumed != nil {
		t.Fatal("expired OTP must not be marked verified")
	}

	// Parallel verification must consume a valid challenge exactly once.
	concurrentPhone := "+967777454772"
	if _, err := pool.Exec(ctx, "INSERT INTO wallet_users(id,phone_e164,phone_verified_at,role,status) VALUES('concurrent-customer',$1,$2,'customer','active')", concurrentPhone, now); err != nil {
		t.Fatal(err)
	}
	concurrentChallenge := Challenge{ID: "concurrent-verify", UserID: "concurrent-customer", Phone: concurrentPhone, Purpose: PurposeLogin, CodeHash: "1212121212121212121212121212121212121212121212121212121212121212", Status: StatusSending, CreatedAt: now, ExpiresAt: now.Add(CodeTTL)}
	if err := store.CreateChallenge(ctx, concurrentChallenge); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkAccepted(ctx, concurrentChallenge.ID, "wa-concurrent"); err != nil {
		t.Fatal(err)
	}
	const parallelVerifications = 12
	start := make(chan struct{})
	var wg sync.WaitGroup
	var successCount, invalidCount int
	var resultMu sync.Mutex
	for i := 0; i < parallelVerifications; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			err := store.VerifyChallenge(ctx, concurrentChallenge.ID, concurrentChallenge.UserID, concurrentPhone, PurposeLogin, concurrentChallenge.CodeHash, now)
			resultMu.Lock()
			defer resultMu.Unlock()
			if err == nil {
				successCount++
			} else if errors.Is(err, ErrInvalidCode) {
				invalidCount++
			} else {
				t.Errorf("unexpected concurrent verification error: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()
	if successCount != 1 || invalidCount != parallelVerifications-1 {
		t.Fatalf("parallel correct-code verification must succeed exactly once: success=%d invalid=%d", successCount, invalidCount)
	}

	// Concurrent resend requests for the same user/phone are serialized;
	// only one challenge may be created inside the 60-second throttle.
	resendRacePhone := "+967777454773"
	if _, err := pool.Exec(ctx, "INSERT INTO wallet_users(id,phone_e164,phone_verified_at,role,status) VALUES('resend-race-customer',$1,$2,'customer','active')", resendRacePhone, now); err != nil {
		t.Fatal(err)
	}
	const parallelRequests = 8
	requestStart := make(chan struct{})
	var requestWG sync.WaitGroup
	var createdCount, limitedCount int
	for i := 0; i < parallelRequests; i++ {
		requestWG.Add(1)
		go func(i int) {
			defer requestWG.Done()
			<-requestStart
			challenge := Challenge{ID: fmt.Sprintf("resend-race-%d", i), UserID: "resend-race-customer", Phone: resendRacePhone, Purpose: PurposeLogin, CodeHash: "abababababababababababababababababababababababababababababababab", Status: StatusSending, CreatedAt: now.Add(4 * time.Hour), ExpiresAt: now.Add(4*time.Hour + CodeTTL)}
			err := store.CreateChallenge(ctx, challenge)
			resultMu.Lock()
			defer resultMu.Unlock()
			if err == nil {
				createdCount++
			} else if errors.Is(err, ErrRateLimited) {
				limitedCount++
			} else {
				t.Errorf("unexpected concurrent OTP request error: %v", err)
			}
		}(i)
	}
	close(requestStart)
	requestWG.Wait()
	if createdCount != 1 || limitedCount != parallelRequests-1 {
		t.Fatalf("parallel OTP requests must enforce resend throttle: created=%d limited=%d", createdCount, limitedCount)
	}

}
