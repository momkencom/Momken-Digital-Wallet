package fees

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestFeePolicyMigrationAndPostgresMakerCheckerLifecycle(t *testing.T) {
	migration, err := os.ReadFile("../../migrations/0036_merchant_fee_policies.sql")
	if err != nil {
		t.Fatal(err)
	}
	if got := string(migration); got == "" || !containsFeePolicyInvariants(got) {
		t.Fatal("fee policy migration is missing versioning, maker-checker, or active-policy constraints")
	}
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL fee policy integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to isolated database: %v", err)
	}
	schema := fmt.Sprintf("wallet_fee_policy_%d", time.Now().UnixNano())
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
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ddl := `CREATE TABLE wallet_users(id TEXT PRIMARY KEY);
	CREATE TABLE wallet_purchases(id TEXT PRIMARY KEY,currency VARCHAR(3),source_balance_id TEXT,destination_balance_id TEXT,precise_amount NUMERIC(78,0));
	CREATE TABLE wallet_security_audit(actor_user_id TEXT,action TEXT,target_type TEXT,target_id TEXT);
	CREATE TABLE wallet_permissions(permission_key TEXT PRIMARY KEY,resource TEXT,action TEXT,description TEXT);
	CREATE TABLE wallet_role_permissions(role_key TEXT,permission_key TEXT REFERENCES wallet_permissions(permission_key),PRIMARY KEY(role_key,permission_key));
	INSERT INTO wallet_users(id) VALUES ('maker-1'),('checker-1'),('maker-2'),('checker-2');
	INSERT INTO wallet_purchases(id,currency,source_balance_id,destination_balance_id,precise_amount) VALUES ('purchase-legacy','YER','bln-customer','bln-merchant',10000);`
	if _, err := pool.Exec(ctx, ddl, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatalf("create isolated fee policy schema: %v", err)
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = conn.Exec(ctx, string(migration), pgx.QueryExecModeSimpleProtocol)
	conn.Release()
	if err != nil {
		t.Fatalf("apply fee policy migration: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE wallet_purchases SET fee_amount=1,merchant_net_amount=9999 WHERE id='purchase-legacy'"); err == nil {
		t.Fatal("purchase fee allocation must be immutable after reservation")
	}

	var legacyFee, legacyNet string
	if err := pool.QueryRow(ctx, "SELECT fee_amount::text,merchant_net_amount::text FROM wallet_purchases WHERE id='purchase-legacy'").Scan(&legacyFee, &legacyNet); err != nil || legacyFee != "0" || legacyNet != "10000" {
		t.Fatalf("legacy purchase fee allocation backfill failed: fee=%s net=%s err=%v", legacyFee, legacyNet, err)
	}
	store := NewPostgresStore(pool)
	first, err := store.CreateDraft(ctx, Policy{
		Currency: "YER", Enabled: true, RateBPS: 200, FixedAmount: "0",
		MinAmount: "1", MaxAmount: "0", RoundingMode: RoundingFloor,
		PlatformBalanceID: "bln-fees-yer", Status: "draft", CreatedBy: "maker-1",
	})
	if err != nil || first.Version != 1 || first.Status != "draft" {
		t.Fatalf("create fee policy draft: %+v err=%v", first, err)
	}
	if _, err := store.Approve(ctx, "YER", first.Version, "maker-1", time.Now().UTC()); err != ErrSelfApproval {
		t.Fatalf("database store must reject maker self-approval, got %v", err)
	}
	approved, err := store.Approve(ctx, "YER", first.Version, "checker-1", time.Now().UTC())
	if err != nil || approved.Status != "approved" || approved.ApprovedBy != "checker-1" {
		t.Fatalf("approve fee policy: %+v err=%v", approved, err)
	}
	active, found, err := store.ActivePolicy(ctx, "YER", time.Now().UTC())
	if err != nil || !found || active.Version != first.Version {
		t.Fatalf("read active fee policy: %+v found=%t err=%v", active, found, err)
	}
	second, err := store.CreateDraft(ctx, Policy{
		Currency: "YER", Enabled: true, RateBPS: 300, FixedAmount: "0",
		MinAmount: "1", MaxAmount: "0", RoundingMode: RoundingFloor,
		PlatformBalanceID: "bln-fees-yer", Status: "draft", CreatedBy: "maker-2",
	})
	if err != nil || second.Version != first.Version+1 {
		t.Fatalf("create second version: %+v err=%v", second, err)
	}
	approvedSecond, err := store.Approve(ctx, "YER", second.Version, "checker-2", time.Now().UTC())
	if err != nil || approvedSecond.Status != "approved" {
		t.Fatalf("approve second version: %+v err=%v", approvedSecond, err)
	}
	rows, err := store.List(ctx, "YER")
	if err != nil || len(rows) != 2 || rows[0].Status != "approved" || rows[1].Status != "retired" {
		t.Fatalf("fee policy history must retain current and retired versions: %#v err=%v", rows, err)
	}
	var audits int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM wallet_security_audit").Scan(&audits); err != nil || audits != 4 {
		t.Fatalf("draft/approval audit trail incomplete: count=%d err=%v", audits, err)
	}
}

func containsFeePolicyInvariants(sql string) bool {
	for _, fragment := range []string{
		"PRIMARY KEY(currency,version)",
		"wallet_fee_policy_one_active_idx",
		"status IN ('draft','approved','retired')",
		"created_by",
		"approved_by",
		"platform_balance_id",
		"wallet_purchase_fee_allocation_immutable_trigger",
		"protect_wallet_purchase_fee_allocation",
	} {
		if !strings.Contains(sql, fragment) {
			return false
		}
	}
	return true
}
