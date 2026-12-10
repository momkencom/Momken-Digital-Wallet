package statements

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresStatementHistoryIncludesTransfersPurchasesFundingAndRefunds(t *testing.T) {
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL statement integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to isolated database: %v", err)
	}
	schema := fmt.Sprintf("wallet_statement_%d", time.Now().UnixNano())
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
	cfg.MaxConns = 2
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	ddl := `CREATE TABLE wallet_users(id TEXT PRIMARY KEY, display_name TEXT, account_number TEXT, role TEXT);
	CREATE TABLE wallets(id TEXT PRIMARY KEY, owner_user_id TEXT NOT NULL, blnk_balance_id TEXT NOT NULL, currency TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'active');
	CREATE TABLE wallet_transfers(id TEXT, actor_id TEXT, source_wallet_id TEXT, destination_wallet_id TEXT, precise_amount NUMERIC, amount_precision BIGINT, currency TEXT, description TEXT, status TEXT, created_at TIMESTAMPTZ);
	CREATE TABLE wallet_merchants(user_id TEXT, business_name TEXT);
	CREATE TABLE wallet_purchases(id TEXT, actor_user_id TEXT, merchant_user_id TEXT, source_wallet_id TEXT, source_balance_id TEXT, destination_balance_id TEXT, precise_amount NUMERIC, amount_precision BIGINT, currency TEXT, description TEXT, status TEXT, created_at TIMESTAMPTZ, fee_amount NUMERIC(78,0) NOT NULL DEFAULT 0, merchant_net_amount NUMERIC(78,0) NOT NULL DEFAULT 0, fee_balance_id TEXT NOT NULL DEFAULT '', blnk_transaction_id TEXT);
	CREATE TABLE wallet_synthetic_fundings(id TEXT, actor_user_id TEXT, wallet_id TEXT, precise_amount NUMERIC, amount_precision BIGINT, currency TEXT, status TEXT, created_at TIMESTAMPTZ);
	CREATE TABLE wallet_purchase_refunds(id TEXT, actor_user_id TEXT, purchase_id TEXT, source_wallet_id TEXT, destination_wallet_id TEXT, source_balance_id TEXT, destination_balance_id TEXT, precise_amount NUMERIC, amount_precision BIGINT, currency TEXT, description TEXT, status TEXT, created_at TIMESTAMPTZ, fee_amount NUMERIC(78,0) NOT NULL DEFAULT 0, merchant_net_amount NUMERIC(78,0) NOT NULL DEFAULT 0, fee_balance_id TEXT NOT NULL DEFAULT '', blnk_transaction_id TEXT);`
	if _, err := pool.Exec(ctx, ddl); err != nil {
		t.Fatalf("create isolated statement schema: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatalf("acquire isolated statement connection: %v", err)
	}
	_, err = conn.Exec(ctx, `
		INSERT INTO wallet_users(id,display_name,account_number,role) VALUES
			('customer-1','Buyer One','123456789','customer'),
			('customer-2','Peer Two','987654321','customer'),
			('merchant-1','Merchant Account','333444555','merchant');
		INSERT INTO wallets(id,owner_user_id,blnk_balance_id,currency) VALUES
			('wallet-1','customer-1','bln-customer-1','YER'),
			('wallet-2','customer-2','bln-customer-2','YER'),
			('wallet-merchant','merchant-1','bln-merchant-1','YER');
		INSERT INTO wallet_merchants(user_id,business_name) VALUES ('merchant-1','Coffee House');
		INSERT INTO wallet_transfers(id,actor_id,source_wallet_id,destination_wallet_id,precise_amount,amount_precision,currency,description,status,created_at)
			VALUES ('transfer-1','customer-1','wallet-1','wallet-2',1000,2,'YER','Peer transfer','applied',$1);
		INSERT INTO wallet_purchases(id,actor_user_id,merchant_user_id,source_wallet_id,source_balance_id,destination_balance_id,precise_amount,amount_precision,currency,description,status,created_at,fee_amount,merchant_net_amount,fee_balance_id,blnk_transaction_id)
			VALUES ('purchase-1','customer-1','merchant-1','wallet-1','bln-customer-1','bln-merchant-1',2500,2,'YER','Coffee purchase','applied',$1,250,2250,'bln-fees','txn-purchase-1');
		INSERT INTO wallet_synthetic_fundings(id,actor_user_id,wallet_id,precise_amount,amount_precision,currency,status,created_at)
			VALUES ('funding-1','customer-1','wallet-1',5000,2,'YER','applied',$1);
		INSERT INTO wallet_purchase_refunds(id,actor_user_id,purchase_id,source_wallet_id,destination_wallet_id,source_balance_id,destination_balance_id,precise_amount,amount_precision,currency,description,status,created_at,fee_amount,merchant_net_amount,fee_balance_id,blnk_transaction_id)
			VALUES ('refund-1','merchant-1','purchase-1','wallet-merchant','wallet-1','bln-merchant-1','bln-customer-1',500,2,'YER','Coffee refund','applied',$1,25,475,'bln-fees','txn-refund-1');
	`, pgx.QueryExecModeSimpleProtocol, now)
	conn.Release()
	if err != nil {
		t.Fatalf("seed statement records: %v", err)
	}

	store := NewPostgresStore(pool)
	counterparties, err := store.ResolveCounterparties(ctx, []string{"bln-customer-2", "bln-merchant-1", "missing-balance"})
	if err != nil {
		t.Fatalf("resolve safe statement counterparty labels: %v", err)
	}
	if counterparties["bln-customer-2"].Name != "Peer Two" || counterparties["bln-customer-2"].MaskedAccountNumber != "••••••••4321" {
		t.Fatalf("customer counterparty should be named and masked: %#v", counterparties["bln-customer-2"])
	}
	if counterparties["bln-merchant-1"].Name != "Coffee House" {
		t.Fatalf("merchant counterparty should use business name: %#v", counterparties["bln-merchant-1"])
	}
	if _, exists := counterparties["missing-balance"]; exists {
		t.Fatal("unknown balance must not produce counterparty data")
	}
	customerEntries, err := store.ListEntries(ctx, "customer-1", "wallet-1", 20, 0, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("list customer statement: %v", err)
	}
	if len(customerEntries) != 4 {
		t.Fatalf("expected transfer, purchase, and funding, got %#v", customerEntries)
	}
	seen := map[string]Entry{}
	for _, entry := range customerEntries {
		seen[entry.ID] = entry
	}
	if seen["transfer-1"].Direction != "debit" || seen["transfer-1"].CounterpartyName != "Peer Two" {
		t.Fatalf("transfer history or counterparty is incorrect: %#v", seen["transfer-1"])
	}
	if seen["purchase-1"].Direction != "debit" || seen["purchase-1"].CounterpartyName != "Coffee House" || seen["purchase-1"].Amount != "2500" || seen["purchase-1"].GrossAmount != "2500" || seen["purchase-1"].FeeAmount != "250" {
		t.Fatalf("merchant purchase history is incorrect: %#v", seen["purchase-1"])
	}
	if seen["funding-1"].Direction != "credit" || seen["funding-1"].CounterpartyName != "Momken funding" {
		t.Fatalf("synthetic funding history is incorrect: %#v", seen["funding-1"])
	}
	if seen["refund-1"].Direction != "credit" || seen["refund-1"].CounterpartyName != "Coffee House" || seen["refund-1"].Amount != "500" || seen["refund-1"].GrossAmount != "500" || seen["refund-1"].FeeAmount != "25" {
		t.Fatalf("purchase refund history is incorrect: %#v", seen["refund-1"])
	}

	merchantEntries, err := store.ListEntries(ctx, "merchant-1", "wallet-merchant", 20, 0, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("list merchant statement: %v", err)
	}
	if len(merchantEntries) != 2 {
		t.Fatalf("merchant statement must include purchase credit and refund debit: %#v", merchantEntries)
	}
	merchantSeen := map[string]Entry{}
	for _, entry := range merchantEntries {
		merchantSeen[entry.ID] = entry
	}
	if merchantSeen["purchase-1"].Direction != "credit" || merchantSeen["purchase-1"].CounterpartyName != "Buyer One" || merchantSeen["purchase-1"].Amount != "2250" || merchantSeen["purchase-1"].GrossAmount != "2500" || merchantSeen["purchase-1"].FeeAmount != "250" ||
		merchantSeen["refund-1"].Direction != "debit" || merchantSeen["refund-1"].CounterpartyName != "Buyer One" || merchantSeen["refund-1"].Amount != "475" || merchantSeen["refund-1"].GrossAmount != "500" || merchantSeen["refund-1"].FeeAmount != "25" {
		t.Fatalf("merchant statement must include purchase credit and payer/refund details: %#v", merchantSeen)
	}

	ledgerEntries := []Entry{
		{ID: "child-purchase", Direction: "debit", Amount: "2500", LedgerParentTransactionID: "txn-purchase-1"},
		{ID: "child-refund", Direction: "credit", Amount: "500", LedgerParentTransactionID: "txn-refund-1"},
	}
	enriched, err := store.EnrichLedgerEntries(ctx, "bln-customer-1", ledgerEntries)
	if err != nil {
		t.Fatalf("enrich Blnk ledger statement postings: %v", err)
	}
	enrichedByID := map[string]Entry{}
	for _, entry := range enriched {
		enrichedByID[entry.ID] = entry
	}
	if enrichedByID["purchase-1"].Amount != "2500" || enrichedByID["purchase-1"].GrossAmount != "2500" || enrichedByID["purchase-1"].FeeAmount != "250" || enrichedByID["purchase-1"].CounterpartyBalanceID != "bln-merchant-1" {
		t.Fatalf("purchase debit must expose gross and fee allocation with merchant counterparty: %#v", enrichedByID["purchase-1"])
	}
	if enrichedByID["refund-1"].Amount != "500" || enrichedByID["refund-1"].GrossAmount != "500" || enrichedByID["refund-1"].FeeAmount != "25" || enrichedByID["refund-1"].CounterpartyBalanceID != "bln-merchant-1" {
		t.Fatalf("refund credit must expose gross and reversed fee allocation with merchant counterparty: %#v", enrichedByID["refund-1"])
	}

	merchantLedgerEntries, err := store.EnrichLedgerEntries(ctx, "bln-merchant-1", []Entry{
		{ID: "purchase-leg", Direction: "credit", Amount: "2250", LedgerParentTransactionID: "txn-purchase-1"},
		{ID: "refund-leg", Direction: "debit", Amount: "475", LedgerParentTransactionID: "txn-refund-1"},
	})
	if err != nil {
		t.Fatalf("enrich merchant ledger statement postings: %v", err)
	}
	if merchantLedgerEntries[0].Amount != "2250" || merchantLedgerEntries[0].FeeAmount != "250" ||
		merchantLedgerEntries[1].Amount != "475" || merchantLedgerEntries[1].FeeAmount != "25" {
		t.Fatalf("merchant statement must show net proceeds and merchant-funded refund portions: %#v", merchantLedgerEntries)
	}
	feeLedgerEntries, err := store.EnrichLedgerEntries(ctx, "bln-fees", []Entry{
		{ID: "fee-purchase-leg", Direction: "credit", Amount: "250", LedgerParentTransactionID: "txn-purchase-1"},
		{ID: "fee-refund-leg", Direction: "debit", Amount: "25", LedgerParentTransactionID: "txn-refund-1"},
	})
	if err != nil {
		t.Fatalf("enrich platform fee ledger postings: %v", err)
	}
	if feeLedgerEntries[0].Amount != "250" || feeLedgerEntries[1].Amount != "25" {
		t.Fatalf("platform fee account must show fee income and fee reversals: %#v", feeLedgerEntries)
	}

	adminEntries, err := store.ListAdminEntries(ctx, "wallet-1", 20, 0, time.Time{}, time.Time{})
	if err != nil {
		t.Fatalf("list admin statement: %v", err)
	}
	if len(adminEntries) != 4 {
		t.Fatalf("admin statement must include all supported posting types, got %#v", adminEntries)
	}
}
