package transfers

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// This test uses an explicitly supplied, disposable PostgreSQL database. It
// never falls back to the application's development or production DSN.
func TestPostgresTransferLockSerializesAcrossStoreInstances(t *testing.T) {
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL lock integration tests")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse test database URL: %v", err)
	}
	cfg.MaxConns = 1 // LockTransfer must not depend on a free pool connection.
	poolA, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect first test pool: %v", err)
	}
	defer poolA.Close()

	cfgB, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse second test database URL: %v", err)
	}
	cfgB.MaxConns = 1
	poolB, err := pgxpool.NewWithConfig(ctx, cfgB)
	if err != nil {
		t.Fatalf("connect second test pool: %v", err)
	}
	defer poolB.Close()

	storeA := NewPostgresStore(poolA)
	storeB := NewPostgresStore(poolB)
	unlockA, err := storeA.LockTransfer(ctx, "integration-lock-same-transfer")
	if err != nil {
		t.Fatalf("acquire first transfer lock: %v", err)
	}

	acquiredB := make(chan func(), 1)
	lockErr := make(chan error, 1)
	go func() {
		unlock, lockErrValue := storeB.LockTransfer(ctx, "integration-lock-same-transfer")
		if lockErrValue != nil {
			lockErr <- lockErrValue
			return
		}
		acquiredB <- unlock
	}()

	waitDeadline := time.Now().Add(3 * time.Second)
	waiting := false
	for time.Now().Before(waitDeadline) {
		select {
		case unlock := <-acquiredB:
			unlock()
			unlockA()
			t.Fatal("second store acquired the same transfer lock while the first store held it")
		case err := <-lockErr:
			unlockA()
			t.Fatalf("second store failed to wait for transfer lock: %v", err)
		default:
		}
		var waitingLocks int
		if err := poolA.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE locktype='advisory' AND NOT granted`).Scan(&waitingLocks); err != nil {
			unlockA()
			t.Fatalf("inspect PostgreSQL advisory lock waiters: %v", err)
		}
		if waitingLocks > 0 {
			waiting = true
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !waiting {
		unlockA()
		t.Fatal("second store did not enter PostgreSQL advisory-lock wait state")
	}

	unlockA()
	select {
	case unlock := <-acquiredB:
		unlock()
	case err := <-lockErr:
		t.Fatalf("second store failed after first lock was released: %v", err)
	case <-ctx.Done():
		t.Fatal("second store did not acquire lock after first store released it")
	}
}

func newIsolatedTransferTestStore(t *testing.T, ctx context.Context, dsn string) (*PostgresStore, *pgxpool.Pool) {
	t.Helper()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to isolated test database: %v", err)
	}
	schema := fmt.Sprintf("wallet_transfer_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, `CREATE SCHEMA `+pgx.Identifier{schema}.Sanitize()); err != nil {
		_ = admin.Close(context.Background())
		t.Fatalf("create isolated test schema: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = admin.Exec(cleanupCtx, `DROP SCHEMA `+pgx.Identifier{schema}.Sanitize()+` CASCADE`)
		_ = admin.Close(cleanupCtx)
	})

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse isolated test database URL: %v", err)
	}
	cfg.MaxConns = 2
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("connect isolated test schema pool: %v", err)
	}
	t.Cleanup(pool.Close)
	_, err = pool.Exec(ctx, `
		CREATE TABLE wallet_transfers (
			id TEXT PRIMARY KEY,
			actor_id TEXT NOT NULL,
			status TEXT NOT NULL,
			blnk_transaction_id TEXT,
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);
		CREATE TABLE wallet_security_audit (
			actor_user_id TEXT NOT NULL,
			action TEXT NOT NULL,
			target_type TEXT NOT NULL,
			target_id TEXT NOT NULL,
			correlation_id TEXT NOT NULL
		);
	`)
	if err != nil {
		t.Fatalf("create transfer test tables: %v", err)
	}
	return NewPostgresStore(pool), pool
}

func TestPostgresTransferUpdateEnforcesTerminalStateAndAuditsOnce(t *testing.T) {
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL state integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	store, pool := newIsolatedTransferTestStore(t, ctx, dsn)

	if _, err := pool.Exec(ctx, `INSERT INTO wallet_transfers(id,actor_id,status,blnk_transaction_id) VALUES('transfer-terminal','actor-1','applied','ledger-1')`); err != nil {
		t.Fatalf("seed terminal transfer: %v", err)
	}
	if err := store.Update(ctx, "transfer-terminal", StatusPending, ""); err != ErrInvalidStatusTransition {
		t.Fatalf("expected terminal transition rejection, got %v", err)
	}
	var status, txnID string
	if err := pool.QueryRow(ctx, `SELECT status,blnk_transaction_id FROM wallet_transfers WHERE id='transfer-terminal'`).Scan(&status, &txnID); err != nil {
		t.Fatalf("read terminal transfer: %v", err)
	}
	if status != StatusApplied || txnID != "ledger-1" {
		t.Fatalf("terminal transfer changed after rejected update: status=%s txn=%s", status, txnID)
	}

	if _, err := pool.Exec(ctx, `INSERT INTO wallet_transfers(id,actor_id,status) VALUES('transfer-unknown','actor-1','unknown')`); err != nil {
		t.Fatalf("seed unknown transfer: %v", err)
	}
	if err := store.Update(ctx, "transfer-unknown", StatusApplied, "ledger-2"); err != nil {
		t.Fatalf("resolve unknown transfer to applied: %v", err)
	}
	if err := store.Update(ctx, "transfer-unknown", StatusApplied, ""); err != nil {
		t.Fatalf("repeat applied result idempotently: %v", err)
	}
	if err := pool.QueryRow(ctx, `SELECT status,blnk_transaction_id FROM wallet_transfers WHERE id='transfer-unknown'`).Scan(&status, &txnID); err != nil {
		t.Fatalf("read resolved transfer: %v", err)
	}
	if status != StatusApplied || txnID != "ledger-2" {
		t.Fatalf("resolved transfer not preserved: status=%s txn=%s", status, txnID)
	}
	var auditCount int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM wallet_security_audit WHERE target_id='transfer-unknown'`).Scan(&auditCount); err != nil {
		t.Fatalf("count transfer audit events: %v", err)
	}
	if auditCount != 1 {
		t.Fatalf("expected one audit event for actual status transition, got %d", auditCount)
	}
}
