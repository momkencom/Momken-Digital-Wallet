package reconciliation

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresSourceIncludesExactMerchantFeeAllocation(t *testing.T) {
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL reconciliation integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to isolated database: %v", err)
	}
	schema := fmt.Sprintf("wallet_recon_%d", time.Now().UnixNano())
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
	ddl := `CREATE TABLE wallet_transfers(reference TEXT,precise_amount NUMERIC,amount_precision BIGINT,currency TEXT,source_balance_id TEXT,destination_balance_id TEXT,status TEXT,created_at TIMESTAMPTZ,id TEXT);
	CREATE TABLE wallet_synthetic_fundings(reference TEXT,precise_amount NUMERIC,amount_precision BIGINT,currency TEXT,source_balance_id TEXT,destination_balance_id TEXT,status TEXT,created_at TIMESTAMPTZ,id TEXT);
	CREATE TABLE wallet_purchases(reference TEXT,precise_amount NUMERIC,amount_precision BIGINT,currency TEXT,source_balance_id TEXT,destination_balance_id TEXT,status TEXT,created_at TIMESTAMPTZ,id TEXT,fee_amount NUMERIC,merchant_net_amount NUMERIC,fee_balance_id TEXT);
	CREATE TABLE wallet_purchase_refunds(reference TEXT,precise_amount NUMERIC,amount_precision BIGINT,currency TEXT,source_balance_id TEXT,destination_balance_id TEXT,status TEXT,created_at TIMESTAMPTZ,id TEXT,fee_amount NUMERIC,merchant_net_amount NUMERIC,fee_balance_id TEXT);`
	if _, err := pool.Exec(ctx, ddl); err != nil {
		t.Fatalf("create isolated reconciliation schema: %v", err)
	}
	now := time.Now().UTC()
	_, err = pool.Exec(ctx, `
		INSERT INTO wallet_transfers VALUES ('wallet-transfer',1000,2,'YER','src','dst','applied',$1,'t1');
		INSERT INTO wallet_synthetic_fundings VALUES ('synthetic-funding',500,2,'YER','test','wallet','applied',$1,'f1');
		INSERT INTO wallet_purchases VALUES ('purchase-fee',10000,2,'YER','bln-customer','bln-merchant','applied',$1,'p1',267,9733,'bln-fees');
		INSERT INTO wallet_purchase_refunds VALUES ('purchase-refund',200,2,'YER','bln-merchant','bln-customer','applied',$1,'r1',5,195,'bln-fees');
	`, pgx.QueryExecModeSimpleProtocol, now)
	if err != nil {
		t.Fatalf("seed posting records: %v", err)
	}
	records, err := NewPostgresSource(pool).ListApplicationRecords(ctx, 10)
	if err != nil {
		t.Fatalf("list application postings: %v", err)
	}
	if len(records) != 4 {
		t.Fatalf("expected four posting records, got %#v", records)
	}
	byRef := make(map[string]Record, len(records))
	for _, record := range records {
		byRef[record.Reference] = record
	}
	purchase := byRef["purchase-fee"]
	if purchase.Amount != "10000" || purchase.FeeAmount != "267" || purchase.MerchantNetAmount != "9733" || purchase.FeeBalanceID != "bln-fees" {
		t.Fatalf("purchase fee allocation was not included in reconciliation extract: %#v", purchase)
	}
	transfer := byRef["wallet-transfer"]
	refund := byRef["purchase-refund"]
	if refund.FeeAmount != "5" || refund.MerchantNetAmount != "195" || refund.FeeBalanceID != "bln-fees" || refund.FeeSplitSide != "source" {
		t.Fatalf("refund fee allocation was not included in reconciliation extract: %#v", refund)
	}
	if transfer.FeeAmount != "0" || transfer.MerchantNetAmount != "1000" || transfer.FeeBalanceID != "" {
		t.Fatalf("non-fee posting must normalize to gross=net and zero fee: %#v", transfer)
	}
}
