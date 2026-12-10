package settlements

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

func TestPostgresSettlementBatchLifecycleIdempotencyAndMakerChecker(t *testing.T) {
	pool, cutoff := newSettlementStoreTestPool(t)
	defer pool.Close()
	store := NewPostgresStore(pool)
	request := CreateRequest{ActorID: "maker", MerchantUserID: "merchant-1", Currency: "YER", CutoffAt: cutoff, IdempotencyKey: "settle-yER-001"}
	batch, created, err := store.CreateBatch(context.Background(), request)
	if err != nil || !created {
		t.Fatalf("create settlement batch: %+v created=%t err=%v", batch, created, err)
	}
	if batch.GrossPurchaseAmount != "15000" || batch.PurchaseFeeAmount != "400" || batch.MerchantNetPurchaseAmount != "14600" ||
		batch.GrossRefundAmount != "2000" || batch.RefundFeeAmount != "53" || batch.MerchantNetRefundAmount != "1947" || batch.NetAmount != "12653" || batch.Status != "draft" {
		t.Fatalf("settlement totals are incorrect: %+v", batch)
	}
	replayed, wasCreated, err := store.CreateBatch(context.Background(), request)
	if err != nil || wasCreated || replayed.ID != batch.ID {
		t.Fatalf("same idempotency request must replay: %+v created=%t err=%v", replayed, wasCreated, err)
	}
	changed := request
	changed.CutoffAt = cutoff.Add(-time.Second)
	if _, _, err := store.CreateBatch(context.Background(), changed); !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("changed request with same key must conflict, got %v", err)
	}
	loaded, items, err := store.GetBatch(context.Background(), batch.ID)
	if err != nil || loaded.ID != batch.ID || len(items) != 3 {
		t.Fatalf("load settlement batch and immutable source items: batch=%+v items=%d err=%v", loaded, len(items), err)
	}
	listed, err := store.ListBatches(context.Background(), ListFilter{MerchantUserID: "merchant-1", Currency: "YER", Status: "draft", Limit: 10})
	if err != nil || len(listed) != 1 || listed[0].ID != batch.ID {
		t.Fatalf("list filtered settlement batches: %#v err=%v", listed, err)
	}
	cancelled, err := store.CancelBatch(context.Background(), batch.ID, "maker")
	if err != nil || cancelled.Status != "cancelled" {
		t.Fatalf("cancel draft and release its allocations: %+v err=%v", cancelled, err)
	}
	secondRequest := request
	secondRequest.IdempotencyKey = "settle-yER-002"
	second, created, err := store.CreateBatch(context.Background(), secondRequest)
	if err != nil || !created || second.NetAmount != "12653" {
		t.Fatalf("cancelled items should be reusable in a new batch: %+v created=%t err=%v", second, created, err)
	}
	if _, err := store.ApproveBatch(context.Background(), second.ID, "maker"); !errors.Is(err, ErrSelfApproval) {
		t.Fatalf("maker must not approve own batch, got %v", err)
	}
	approved, err := store.ApproveBatch(context.Background(), second.ID, "checker")
	if err != nil || approved.Status != "approved" || approved.ApprovedBy != "checker" {
		t.Fatalf("checker approval failed: %+v err=%v", approved, err)
	}
	if _, err := store.CancelBatch(context.Background(), second.ID, "maker"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("approved batch must not be cancelled, got %v", err)
	}

	sar, created, err := store.CreateBatch(context.Background(), CreateRequest{ActorID: "maker", MerchantUserID: "merchant-1", Currency: "SAR", CutoffAt: cutoff, IdempotencyKey: "settle-sar-001"})
	if err != nil || !created || sar.Currency != "SAR" || sar.NetAmount != "7000" {
		t.Fatalf("currencies must settle independently: %+v created=%t err=%v", sar, created, err)
	}

	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, key := range []string{"merchant2-a", "merchant2-b"} {
		wg.Add(1)
		go func(k string) {
			defer wg.Done()
			_, _, e := store.CreateBatch(context.Background(), CreateRequest{ActorID: "maker", MerchantUserID: "merchant-2", Currency: "YER", CutoffAt: cutoff, IdempotencyKey: k})
			results <- e
		}(key)
	}
	wg.Wait()
	close(results)
	createdCount, emptyCount := 0, 0
	for e := range results {
		if e == nil {
			createdCount++
		} else if errors.Is(e, ErrNoSettlementItems) {
			emptyCount++
		} else {
			t.Fatalf("unexpected concurrent settlement error: %v", e)
		}
	}
	if createdCount != 1 || emptyCount != 1 {
		t.Fatalf("concurrent batches must allocate source once: created=%d empty=%d", createdCount, emptyCount)
	}
	if _, _, err := store.CreateBatch(context.Background(), CreateRequest{ActorID: "maker", MerchantUserID: "merchant-3", Currency: "YER", CutoffAt: cutoff, IdempotencyKey: "negative-net"}); !errors.Is(err, ErrNonPositiveSettlement) {
		t.Fatalf("negative merchant payable must not create a payout batch, got %v", err)
	}
	if _, _, err := store.CreateBatch(context.Background(), CreateRequest{ActorID: "maker", MerchantUserID: "merchant-4", Currency: "YER", CutoffAt: cutoff, IdempotencyKey: "precision-mismatch"}); !errors.Is(err, ErrPrecisionMismatch) {
		t.Fatalf("mixed currency precision must fail closed, got %v", err)
	}
}

func newSettlementStoreTestPool(t *testing.T) (*pgxpool.Pool, time.Time) {
	t.Helper()
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL settlement repository tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to isolated database: %v", err)
	}
	schema := fmt.Sprintf("wallet_settlement_store_%d", time.Now().UnixNano())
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
	cfg.MaxConns = 6
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	cutoff := time.Now().UTC().Add(-time.Minute)
	ddl := `CREATE TABLE wallet_users(id TEXT PRIMARY KEY,role TEXT,status TEXT);
	CREATE TABLE wallet_merchants(user_id TEXT PRIMARY KEY REFERENCES wallet_users(id),status TEXT);
	CREATE TABLE wallet_purchases(id TEXT PRIMARY KEY,merchant_user_id TEXT NOT NULL,reference TEXT NOT NULL,currency VARCHAR(3) NOT NULL,amount_precision BIGINT NOT NULL,precise_amount NUMERIC(78,0) NOT NULL,fee_amount NUMERIC(78,0) NOT NULL,merchant_net_amount NUMERIC(78,0) NOT NULL,status TEXT NOT NULL,created_at TIMESTAMPTZ NOT NULL,source_balance_id TEXT NOT NULL DEFAULT '',destination_balance_id TEXT NOT NULL DEFAULT '',fee_balance_id TEXT NOT NULL DEFAULT '');
	CREATE TABLE wallet_purchase_refunds(id TEXT PRIMARY KEY,actor_user_id TEXT NOT NULL,reference TEXT NOT NULL,currency VARCHAR(3) NOT NULL,amount_precision BIGINT NOT NULL,precise_amount NUMERIC(78,0) NOT NULL,fee_amount NUMERIC(78,0) NOT NULL,merchant_net_amount NUMERIC(78,0) NOT NULL,status TEXT NOT NULL,created_at TIMESTAMPTZ NOT NULL,source_balance_id TEXT NOT NULL DEFAULT '',destination_balance_id TEXT NOT NULL DEFAULT '',fee_balance_id TEXT NOT NULL DEFAULT '');
	CREATE TABLE wallet_permissions(permission_key TEXT PRIMARY KEY,resource TEXT,action TEXT,description TEXT);
	CREATE TABLE wallet_role_permissions(role_key TEXT,permission_key TEXT REFERENCES wallet_permissions(permission_key),PRIMARY KEY(role_key,permission_key));
	CREATE TABLE wallet_security_audit(actor_user_id TEXT,action TEXT,target_type TEXT,target_id TEXT,correlation_id TEXT);
	INSERT INTO wallet_users(id,role,status) VALUES ('maker','admin','active'),('checker','admin','active'),('merchant-1','merchant','active'),('merchant-2','merchant','active'),('merchant-3','merchant','active'),('merchant-4','merchant','active');
	INSERT INTO wallet_merchants(user_id,status) VALUES ('merchant-1','active'),('merchant-2','active'),('merchant-3','active'),('merchant-4','active');
	INSERT INTO wallet_purchases(id,merchant_user_id,reference,currency,amount_precision,precise_amount,fee_amount,merchant_net_amount,status,created_at,source_balance_id,destination_balance_id,fee_balance_id) VALUES
	('p-yer-1','merchant-1','ref-p1','YER',2,10000,267,9733,'applied',now()-interval '5 minutes','customer-balance-1','merchant-balance-1','fee-balance-1'),
	('p-yer-2','merchant-1','ref-p2','YER',2,5000,133,4867,'applied',now()-interval '4 minutes','customer-balance-2','merchant-balance-1','fee-balance-1'),
	('p-sar-1','merchant-1','ref-p3','SAR',2,7000,0,7000,'applied',now()-interval '4 minutes','customer-balance-sar','merchant-balance-sar',''),
	('p-concurrent','merchant-2','ref-p4','YER',2,8000,100,7900,'applied',now()-interval '4 minutes','customer-balance-3','merchant-balance-2','fee-balance-2'),
	('p-precision-1','merchant-4','ref-p5','YER',2,1000,10,990,'applied',now()-interval '4 minutes','customer-balance-4','merchant-balance-4','fee-balance-4'),
	('p-precision-2','merchant-4','ref-p6','YER',3,1000,10,990,'applied',now()-interval '3 minutes','customer-balance-5','merchant-balance-4','fee-balance-4'),
	('p-after-cutoff','merchant-1','ref-p7','YER',2,1000,0,1000,'applied',now(),'customer-balance-6','merchant-balance-1','');
	INSERT INTO wallet_purchase_refunds(id,actor_user_id,reference,currency,amount_precision,precise_amount,fee_amount,merchant_net_amount,status,created_at,source_balance_id,destination_balance_id,fee_balance_id) VALUES
	('r-yer-1','merchant-1','ref-r1','YER',2,2000,53,1947,'applied',now()-interval '3 minutes','merchant-balance-1','customer-balance-1','fee-balance-1'),
	('r-negative','merchant-3','ref-r2','YER',2,1000,0,1000,'applied',now()-interval '3 minutes','merchant-balance-3','customer-balance-7','');`
	if _, err := pool.Exec(ctx, ddl); err != nil {
		pool.Close()
		t.Fatalf("create settlement repository schema: %v", err)
	}
	for _, migrationPath := range []string{"../../migrations/0038_merchant_settlement_batches.sql", "../../migrations/0041_merchant_settlement_reconciliation.sql"} {
		migration, readErr := os.ReadFile(migrationPath)
		if readErr != nil {
			pool.Close()
			t.Fatal(readErr)
		}
		conn, acquireErr := pool.Acquire(ctx)
		if acquireErr != nil {
			pool.Close()
			t.Fatal(acquireErr)
		}
		_, execErr := conn.Exec(ctx, string(migration), pgx.QueryExecModeSimpleProtocol)
		conn.Release()
		if execErr != nil {
			pool.Close()
			t.Fatalf("apply settlement migration %s: %v", migrationPath, execErr)
		}
	}
	return pool, cutoff
}

func TestPostgresSettlementRejectsOversizedPostingWindow(t *testing.T) {
	pool, cutoff := newSettlementStoreTestPool(t)
	defer pool.Close()
	_, err := pool.Exec(context.Background(), `INSERT INTO wallet_purchases(
		id,merchant_user_id,reference,currency,amount_precision,precise_amount,fee_amount,merchant_net_amount,status,created_at)
		SELECT 'bulk-'||n::text,'merchant-1','bulk-ref-'||n::text,'YER',2,100,0,100,'applied',now()-interval '10 minutes'
		FROM generate_series(1,10001) n`)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = NewPostgresStore(pool).CreateBatch(context.Background(), CreateRequest{
		ActorID: "maker", MerchantUserID: "merchant-1", Currency: "YER", CutoffAt: cutoff, IdempotencyKey: "oversized-settlement",
	})
	if !errors.Is(err, ErrTooManySettlementItems) {
		t.Fatalf("settlement source scan must enforce a hard item bound: %v", err)
	}
}
