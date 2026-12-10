package auth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresPasswordRecoveryChangesPasswordAndRevokesEverySession(t *testing.T) {
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL auth integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to isolated database: %v", err)
	}
	schema := fmt.Sprintf("wallet_auth_recovery_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		_ = admin.Close(context.Background())
		t.Fatal(err)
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
	ddl := `CREATE TABLE wallet_users (
		id TEXT PRIMARY KEY, status TEXT NOT NULL, phone_e164 TEXT,
		phone_verified_at TIMESTAMPTZ, password_hash TEXT NOT NULL, updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
	);
	CREATE TABLE wallet_auth_sessions (
		token_hash CHAR(64) PRIMARY KEY, user_id TEXT NOT NULL, expires_at TIMESTAMPTZ NOT NULL,
		refresh_token_hash CHAR(64), refresh_expires_at TIMESTAMPTZ, family_id CHAR(64), revoked_at TIMESTAMPTZ
	);
	CREATE TABLE wallet_security_audit (
		actor_user_id TEXT, action TEXT NOT NULL, target_type TEXT NOT NULL, target_id TEXT NOT NULL
	);`
	if _, err := pool.Exec(ctx, ddl); err != nil {
		t.Fatalf("create isolated auth tables: %v", err)
	}
	now := time.Now().UTC()
	if _, err := pool.Exec(ctx, `INSERT INTO wallet_users(id,status,phone_e164,phone_verified_at,password_hash)
		VALUES('recovery-user','active','+967777454765',$1,'old-hash')`, now); err != nil {
		t.Fatal(err)
	}
	for _, tokenHash := range []string{
		"1111111111111111111111111111111111111111111111111111111111111111",
		"2222222222222222222222222222222222222222222222222222222222222222",
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO wallet_auth_sessions(token_hash,user_id,expires_at)
			VALUES($1,'recovery-user',$2)`, tokenHash, now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	store := NewPostgresStore(pool)
	if err := store.ResetPasswordAndRevokeSessions(ctx, "recovery-user", "+967777454765", "new-hash"); err != nil {
		t.Fatalf("reset password: %v", err)
	}
	var passwordHash string
	if err := pool.QueryRow(ctx, "SELECT password_hash FROM wallet_users WHERE id='recovery-user'").Scan(&passwordHash); err != nil {
		t.Fatal(err)
	}
	if passwordHash != "new-hash" {
		t.Fatalf("password hash not updated: %q", passwordHash)
	}
	var activeSessions int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM wallet_auth_sessions WHERE user_id='recovery-user' AND revoked_at IS NULL").Scan(&activeSessions); err != nil {
		t.Fatal(err)
	}
	if activeSessions != 0 {
		t.Fatalf("expected every session revoked, got %d active", activeSessions)
	}
	var auditCount int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM wallet_security_audit WHERE actor_user_id='recovery-user' AND action='auth.password_recovered'").Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Fatalf("expected one recovery audit event, got %d", auditCount)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO wallet_users(id,status,password_hash) VALUES('unverified-user','active','unchanged')`); err != nil {
		t.Fatal(err)
	}
	if err := store.ResetPasswordAndRevokeSessions(ctx, "unverified-user", "+967777454765", "must-not-apply"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("unverified phone account must not be eligible for recovery: %v", err)
	}
}

func TestPostgresSessionSecurityDeviceDetectionAndRevokeOthers(t *testing.T) {
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL auth integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to isolated database: %v", err)
	}
	schema := fmt.Sprintf("wallet_auth_sessions_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		_ = admin.Close(context.Background())
		t.Fatal(err)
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
	_, err = pool.Exec(ctx, `CREATE TABLE wallet_auth_sessions (token_hash CHAR(64) PRIMARY KEY,user_id TEXT NOT NULL,expires_at TIMESTAMPTZ NOT NULL,refresh_expires_at TIMESTAMPTZ,created_at TIMESTAMPTZ NOT NULL DEFAULT now(),revoked_at TIMESTAMPTZ,user_agent TEXT,ip_address INET); CREATE TABLE wallet_security_audit(actor_user_id TEXT,action TEXT NOT NULL,target_type TEXT NOT NULL,target_id TEXT NOT NULL);`)
	if err != nil {
		t.Fatalf("create isolated session tables: %v", err)
	}
	store := NewPostgresStore(pool)
	if _, err := pool.Exec(ctx, `INSERT INTO wallet_auth_sessions(token_hash,user_id,expires_at,user_agent,ip_address) VALUES($1,'session-user',now()+interval '1 hour','MomkenWallet/1 Android 13','192.0.2.10')`, strings.Repeat("1", 64)); err != nil {
		t.Fatal(err)
	}
	known, err := store.HasKnownDevice(ctx, "session-user", "MomkenWallet/1 Android 13")
	if err != nil || !known {
		t.Fatalf("expected known device, known=%v err=%v", known, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO wallet_auth_sessions(token_hash,user_id,expires_at,refresh_expires_at,user_agent) VALUES($1,'session-user',now()-interval '1 hour',now()+interval '1 day','MomkenWallet/2 Android 14'),($2,'session-user',now()+interval '1 hour',now()+interval '1 day','MomkenWallet/1 Android 13')`, strings.Repeat("2", 64), strings.Repeat("3", 64)); err != nil {
		t.Fatal(err)
	}
	sessions, err := store.ActiveSessionsByUser(ctx, "session-user")
	if err != nil {
		t.Fatal(err)
	}
	if len(sessions) != 3 {
		t.Fatalf("expected all three refreshable sessions, got %d", len(sessions))
	}
	var expiredAccessStillRefreshable bool
	for _, session := range sessions {
		if session.TokenHash == strings.Repeat("2", 64) && session.ExpiresAt.After(time.Now().UTC()) {
			expiredAccessStillRefreshable = true
		}
	}
	if !expiredAccessStillRefreshable {
		t.Fatal("session with expired access token and valid refresh token must be listed")
	}
	count, err := store.RevokeOtherSessionsWithAudit(ctx, "session-user", strings.Repeat("1", 64))
	if err != nil || count != 2 {
		t.Fatalf("expected two other sessions revoked, count=%d err=%v", count, err)
	}
	var active int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM wallet_auth_sessions WHERE user_id='session-user' AND revoked_at IS NULL`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 1 {
		t.Fatalf("expected current session to remain active, got %d", active)
	}
	var auditCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM wallet_security_audit WHERE action='auth.sessions.others_revoked'`).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 1 {
		t.Fatalf("expected one session-revocation audit event, got %d", auditCount)
	}
}

func TestPostgresRefreshRotationAndReplayRevokeEntireFamily(t *testing.T) {
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL auth integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to isolated database: %v", err)
	}
	schema := fmt.Sprintf("wallet_auth_refresh_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		_ = admin.Close(context.Background())
		t.Fatal(err)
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
	cfg.MaxConns = 4
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ddl := `CREATE TABLE wallet_users (
		id TEXT PRIMARY KEY,email TEXT,password_hash TEXT NOT NULL,role TEXT NOT NULL,status TEXT NOT NULL,
		created_at TIMESTAMPTZ NOT NULL,account_number TEXT,phone_e164 TEXT,phone_verified_at TIMESTAMPTZ,
		display_name TEXT,alternate_number TEXT
	);
	CREATE TABLE wallet_auth_sessions (
		token_hash CHAR(64) PRIMARY KEY,user_id TEXT NOT NULL,expires_at TIMESTAMPTZ NOT NULL,
		refresh_token_hash CHAR(64),refresh_expires_at TIMESTAMPTZ,family_id CHAR(64),revoked_at TIMESTAMPTZ,
		replaced_by_token_hash CHAR(64),user_agent TEXT,ip_address INET
	);
	CREATE TABLE wallet_security_audit (
		actor_user_id TEXT,action TEXT NOT NULL,target_type TEXT NOT NULL,target_id TEXT NOT NULL
	);`
	if _, err := pool.Exec(ctx, ddl); err != nil {
		t.Fatalf("create isolated refresh tables: %v", err)
	}
	now := time.Now().UTC()
	if _, err := pool.Exec(ctx, `INSERT INTO wallet_users(id,password_hash,role,status,created_at,account_number,display_name) VALUES('refresh-user','test-hash','customer','active',$1,'100000000001','Integration User')`, now); err != nil {
		t.Fatal(err)
	}
	const oldRefresh = "original-refresh-token-for-postgres-integration"
	oldRefreshHash := hashToken(oldRefresh)
	family := strings.Repeat("a", 64)
	if _, err := pool.Exec(ctx, `INSERT INTO wallet_auth_sessions(token_hash,user_id,expires_at,refresh_token_hash,refresh_expires_at,family_id)
		VALUES($1,'refresh-user',$2,$3,$4,$5)`, strings.Repeat("b", 64), now.Add(time.Hour), oldRefreshHash, now.Add(24*time.Hour), family); err != nil {
		t.Fatal(err)
	}
	service := NewService(NewPostgresStore(pool), testClock{now: now})
	rotated, err := service.Refresh(ctx, oldRefresh)
	if err != nil {
		t.Fatalf("first refresh must rotate credentials: %v", err)
	}
	if rotated.Token == "" || rotated.RefreshToken == "" || rotated.RefreshToken == oldRefresh {
		t.Fatal("rotation must return fresh access and refresh tokens")
	}
	var oldRevoked *time.Time
	var replacedBy string
	if err := pool.QueryRow(ctx, `SELECT revoked_at,replaced_by_token_hash FROM wallet_auth_sessions WHERE refresh_token_hash=$1`, oldRefreshHash).Scan(&oldRevoked, &replacedBy); err != nil {
		t.Fatal(err)
	}
	if oldRevoked == nil || replacedBy != hashToken(rotated.Token) {
		t.Fatalf("old session must be revoked and linked to replacement: revoked=%v replaced=%q", oldRevoked, replacedBy)
	}
	if _, err := service.Refresh(ctx, oldRefresh); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("replayed refresh token must be rejected, got %v", err)
	}
	var newRevoked *time.Time
	if err := pool.QueryRow(ctx, `SELECT revoked_at FROM wallet_auth_sessions WHERE refresh_token_hash=$1`, hashToken(rotated.RefreshToken)).Scan(&newRevoked); err != nil {
		t.Fatal(err)
	}
	if newRevoked == nil {
		t.Fatal("replay detection must revoke the newly rotated session in the same family")
	}
	var replayAudit int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM wallet_security_audit WHERE action='auth.refresh_reuse_detected' AND actor_user_id='refresh-user'`).Scan(&replayAudit); err != nil {
		t.Fatal(err)
	}
	if replayAudit != 1 {
		t.Fatalf("expected one refresh replay audit event, got %d", replayAudit)
	}

	// Two callers racing with the same live refresh credential must never
	// leave two usable sessions in the same family.
	const concurrentRefresh = "concurrent-refresh-token-for-postgres-integration"
	concurrentHash := hashToken(concurrentRefresh)
	concurrentFamily := strings.Repeat("c", 64)
	if _, err := pool.Exec(ctx, `INSERT INTO wallet_auth_sessions(token_hash,user_id,expires_at,refresh_token_hash,refresh_expires_at,family_id)
		VALUES($1,'refresh-user',$2,$3,$4,$5)`, strings.Repeat("d", 64), now.Add(time.Hour), concurrentHash, now.Add(24*time.Hour), concurrentFamily); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	type refreshOutcome struct {
		result Result
		err    error
	}
	outcomes := make(chan refreshOutcome, 2)
	for i := 0; i < 2; i++ {
		go func() {
			<-start
			result, err := service.Refresh(ctx, concurrentRefresh)
			outcomes <- refreshOutcome{result: result, err: err}
		}()
	}
	close(start)
	successes, rejected := 0, 0
	for i := 0; i < 2; i++ {
		outcome := <-outcomes
		if outcome.err == nil && outcome.result.Token != "" && outcome.result.RefreshToken != "" {
			successes++
		} else if errors.Is(outcome.err, ErrUnauthenticated) {
			rejected++
		} else {
			t.Fatalf("concurrent refresh returned unexpected outcome: err=%v", outcome.err)
		}
	}
	if successes != 1 || rejected != 1 {
		t.Fatalf("expected exactly one successful rotation and one rejection, successes=%d rejected=%d", successes, rejected)
	}
	var activeConcurrent int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM wallet_auth_sessions WHERE family_id=$1 AND revoked_at IS NULL`, concurrentFamily).Scan(&activeConcurrent); err != nil {
		t.Fatal(err)
	}
	if activeConcurrent != 0 {
		t.Fatalf("concurrent replay must revoke the entire session family, active sessions=%d", activeConcurrent)
	}
}
