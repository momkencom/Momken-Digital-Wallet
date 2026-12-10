package limits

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

func TestPostgresLimitPoliciesReserveVelocityAndReleaseSafely(t *testing.T) {
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL transaction limit tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect isolated database: %v", err)
	}
	schema := fmt.Sprintf("wallet_limits_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		_ = admin.Close(context.Background())
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_, _ = admin.Exec(cleanup, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		_ = admin.Close(cleanup)
	})
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 8
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ddl := `CREATE TABLE wallet_users(id TEXT PRIMARY KEY,role TEXT NOT NULL,status TEXT NOT NULL);
	CREATE TABLE wallet_security_audit(actor_user_id TEXT,action TEXT,target_type TEXT,target_id TEXT);
	CREATE TABLE wallet_permissions(permission_key TEXT PRIMARY KEY,resource TEXT,action TEXT,description TEXT);
	CREATE TABLE wallet_role_permissions(role_key TEXT,permission_key TEXT REFERENCES wallet_permissions(permission_key),PRIMARY KEY(role_key,permission_key));
	INSERT INTO wallet_users(id,role,status) VALUES ('admin-1','admin','active'),('admin-2','admin','active'),('customer-1','customer','active'),('merchant-1','merchant','active');`
	if _, err := pool.Exec(ctx, ddl, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatalf("create isolated schema: %v", err)
	}
	migration, err := os.ReadFile("../../migrations/0039_transaction_limits.sql")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, string(migration), pgx.QueryExecModeSimpleProtocol)
	conn.Release()
	if err != nil {
		t.Fatalf("apply transaction limit migration: %v", err)
	}
	now := time.Date(2026, 12, 10, 21, 42, 0, 0, time.FixedZone("local", 3*60*60))
	service := NewService(NewPostgresStore(pool), fixedClock{at: now})
	draft, err := service.CreateDraft(ctx, "admin-1", DraftRequest{
		Currency: "YER", ActorRole: "customer", OperationType: "wallet_transfer", Enabled: true,
		MaxTransactionAmount: "6000", DailyAmountLimit: "10000", DailyTransactionLimit: 2,
		MonthlyAmountLimit: "20000", MonthlyTransactionLimit: 4,
	})
	if err != nil || draft.Version != 1 || draft.Status != "draft" {
		t.Fatalf("create limit policy: %+v err=%v", draft, err)
	}
	if _, err := service.Approve(ctx, "admin-1", "YER", "customer", "wallet_transfer", draft.Version); !errors.Is(err, ErrSelfApproval) {
		t.Fatalf("maker self approval must fail: %v", err)
	}
	approved, err := service.Approve(ctx, "admin-2", "YER", "customer", "wallet_transfer", draft.Version)
	if err != nil || approved.Status != "approved" {
		t.Fatalf("approve limit policy: %+v err=%v", approved, err)
	}
	disabledDraft, err := service.CreateDraft(ctx, "admin-1", DraftRequest{Currency: "YER", ActorRole: "customer", OperationType: "merchant_purchase", Enabled: false, MaxTransactionAmount: "6000", DailyAmountLimit: "10000", DailyTransactionLimit: 2, MonthlyAmountLimit: "20000", MonthlyTransactionLimit: 4})
	if err != nil {
		t.Fatalf("create disabled policy: %v", err)
	}
	if _, err := service.Approve(ctx, "admin-2", "YER", "customer", "merchant_purchase", disabledDraft.Version); err != nil {
		t.Fatalf("approve disabled policy: %v", err)
	}
	if err := service.Reserve(ctx, "customer-1", "purchase-disabled", "merchant_purchase", "100", "YER"); !errors.Is(err, ErrPolicyDisabled) {
		t.Fatalf("disabled policy must stop new operation reservations: %v", err)
	}
	if err := service.Reserve(ctx, "customer-1", "op-1", "wallet_transfer", "4000", "YER"); err != nil {
		t.Fatalf("first reservation rejected: %v", err)
	}
	if err := service.Reserve(ctx, "customer-1", "op-1", "wallet_transfer", "4000", "YER"); err != nil {
		t.Fatalf("same operation must be idempotent: %v", err)
	}
	if err := service.Reserve(ctx, "customer-1", "op-1", "merchant_purchase", "4000", "YER"); !errors.Is(err, ErrReservationConflict) {
		t.Fatalf("same operation ID cannot be reused for a different operation type: %v", err)
	}
	if err := service.Reserve(ctx, "customer-1", "op-1", "wallet_transfer", "4001", "YER"); !errors.Is(err, ErrReservationConflict) {
		t.Fatalf("same operation with different amount must conflict: %v", err)
	}
	if err := service.Reserve(ctx, "customer-1", "op-2", "wallet_transfer", "6001", "YER"); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("daily amount cap must be enforced: %v", err)
	}
	if err := service.Reserve(ctx, "customer-1", "op-2", "wallet_transfer", "6000", "YER"); err != nil {
		t.Fatalf("amount exactly at daily cap should be allowed: %v", err)
	}
	if err := service.Reserve(ctx, "customer-1", "op-3", "wallet_transfer", "1", "YER"); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("daily transaction count cap must be enforced: %v", err)
	}
	if err := service.MarkApplied(ctx, "op-1"); err != nil {
		t.Fatalf("mark reservation applied: %v", err)
	}
	if err := service.Release(ctx, "op-1"); !errors.Is(err, ErrReservationConflict) {
		t.Fatalf("applied reservation must never be released: %v", err)
	}
	if err := service.Release(ctx, "op-2"); err != nil {
		t.Fatalf("release rejected operation reservation: %v", err)
	}
	if err := service.Reserve(ctx, "customer-1", "op-3", "wallet_transfer", "6000", "YER"); err != nil {
		t.Fatalf("released reservation must free velocity capacity: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE wallet_transaction_limit_reservations SET precise_amount=1 WHERE operation_id='op-1'"); err == nil {
		t.Fatal("reservation financial amount must be immutable")
	}
	if _, err := pool.Exec(ctx, "DELETE FROM wallet_transaction_limit_reservations WHERE operation_id='op-1'"); err == nil {
		t.Fatal("limit reservation must not be deletable")
	}
}

func TestPostgresLimitReservationSerializesConcurrentRequests(t *testing.T) {
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL transaction limit tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	schema := fmt.Sprintf("wallet_limits_race_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		_ = admin.Close(context.Background())
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_, _ = admin.Exec(cleanup, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
		_ = admin.Close(cleanup)
	})
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MaxConns = 8
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ddl := `CREATE TABLE wallet_users(id TEXT PRIMARY KEY,role TEXT NOT NULL,status TEXT NOT NULL);
	CREATE TABLE wallet_security_audit(actor_user_id TEXT,action TEXT,target_type TEXT,target_id TEXT);
	CREATE TABLE wallet_permissions(permission_key TEXT PRIMARY KEY,resource TEXT,action TEXT,description TEXT);
	CREATE TABLE wallet_role_permissions(role_key TEXT,permission_key TEXT REFERENCES wallet_permissions(permission_key),PRIMARY KEY(role_key,permission_key));
	INSERT INTO wallet_users(id,role,status) VALUES ('admin-1','admin','active'),('admin-2','admin','active'),('customer-1','customer','active');`
	if _, err := pool.Exec(ctx, ddl, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatal(err)
	}
	migration, err := os.ReadFile("../../migrations/0039_transaction_limits.sql")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, string(migration), pgx.QueryExecModeSimpleProtocol)
	conn.Release()
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(NewPostgresStore(pool), fixedClock{at: time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)})
	draft, err := service.CreateDraft(ctx, "admin-1", DraftRequest{Currency: "YER", ActorRole: "customer", OperationType: "wallet_transfer", Enabled: true, MaxTransactionAmount: "7000", DailyAmountLimit: "10000", DailyTransactionLimit: 5, MonthlyAmountLimit: "30000", MonthlyTransactionLimit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Approve(ctx, "admin-2", "YER", "customer", "wallet_transfer", draft.Version); err != nil {
		t.Fatal(err)
	}
	type result struct{ err error }
	results := make(chan result, 2)
	var wg sync.WaitGroup
	for _, id := range []string{"race-a", "race-b"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			results <- result{err: service.Reserve(ctx, "customer-1", id, "wallet_transfer", "6000", "YER")}
		}(id)
	}
	wg.Wait()
	close(results)
	success, rejected := 0, 0
	for item := range results {
		if item.err == nil {
			success++
		} else if errors.Is(item.err, ErrLimitExceeded) {
			rejected++
		} else {
			t.Fatalf("unexpected concurrent reservation error: %v", item.err)
		}
	}
	if success != 1 || rejected != 1 {
		t.Fatalf("only one 6,000 reservation may fit a 10,000 daily limit: success=%d rejected=%d", success, rejected)
	}
}
