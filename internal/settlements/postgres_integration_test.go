package settlements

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

func TestSettlementMigrationEnforcesImmutableBalancedBatchesAndMakerChecker(t *testing.T) {
	migration, err := os.ReadFile("../../migrations/0038_merchant_settlement_batches.sql")
	if err != nil {
		t.Fatal(err)
	}
	sql := string(migration)
	for _, fragment := range []string{
		"wallet_merchant_settlement_batches", "wallet_merchant_settlement_items",
		"wallet_merchant_settlement_active_source_uidx", "DEFERRABLE INITIALLY DEFERRED",
		"merchant_net_amount", "admin.merchant_settlements.read", "admin.merchant_settlements.manage",
		"admin.merchant_settlements.approve", "approved_by", "allocation_status",
	} {
		if !strings.Contains(sql, fragment) {
			t.Fatalf("settlement migration missing invariant %q", fragment)
		}
	}
	reconciliationMigration, err := os.ReadFile("../../migrations/0041_merchant_settlement_reconciliation.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{
		"wallet_merchant_settlement_reconciliation_runs", "wallet_merchant_settlement_reconciliation_items",
		"append-only", "admin.merchant_settlements.reconcile",
		"wallet_msr_runs_immutable", "wallet_msr_items_immutable", "wallet_msr_run_guard", "wallet_msr_item_guard",
		"wallet_msr_run_complete", "wallet_msr_items_complete", "wallet_msr_runs_no_truncate", "wallet_msr_items_no_truncate",
	} {
		if !strings.Contains(string(reconciliationMigration), fragment) {
			t.Fatalf("settlement reconciliation migration missing invariant %q", fragment)
		}
	}
	beneficiaryMigration, err := os.ReadFile("../../migrations/0043_merchant_beneficiary_onboarding.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"wallet_merchant_beneficiary_events", "wallet_beneficiary_guard", "wallet_beneficiary_events_immutable", "wallet_beneficiary_events_no_truncate", "admin.merchant_beneficiaries.verify"} {
		if !strings.Contains(string(beneficiaryMigration), fragment) {
			t.Fatalf("beneficiary migration missing %q", fragment)
		}
	}
	payoutMigration, err := os.ReadFile("../../migrations/0042_merchant_payout_orchestration.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{"wallet_merchant_payout_beneficiaries", "wallet_merchant_payouts", "wallet_merchant_payout_events", "wallet_payout_guard", "wallet_payout_events_immutable", "wallet_payout_events_no_truncate", "admin.merchant_payouts.approve"} {
		if !strings.Contains(string(payoutMigration), fragment) {
			t.Fatalf("payout migration missing invariant %q", fragment)
		}
	}
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL settlement migration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to isolated database: %v", err)
	}
	schema := fmt.Sprintf("wallet_settlement_%d", time.Now().UnixNano())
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
	cfg.MaxConns = 4
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	ddl := `CREATE TABLE wallet_users(id TEXT PRIMARY KEY,role TEXT,status TEXT);
	CREATE TABLE wallet_merchants(user_id TEXT PRIMARY KEY REFERENCES wallet_users(id),status TEXT);
	CREATE TABLE wallet_purchases(
		id TEXT PRIMARY KEY,merchant_user_id TEXT NOT NULL,reference TEXT NOT NULL,currency VARCHAR(3) NOT NULL,
		amount_precision BIGINT NOT NULL,precise_amount NUMERIC(78,0) NOT NULL,fee_amount NUMERIC(78,0) NOT NULL,
		merchant_net_amount NUMERIC(78,0) NOT NULL,status TEXT NOT NULL,created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		source_balance_id TEXT NOT NULL DEFAULT '',destination_balance_id TEXT NOT NULL DEFAULT '',fee_balance_id TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE wallet_purchase_refunds(
		id TEXT PRIMARY KEY,actor_user_id TEXT NOT NULL,reference TEXT NOT NULL,currency VARCHAR(3) NOT NULL,
		amount_precision BIGINT NOT NULL,precise_amount NUMERIC(78,0) NOT NULL,fee_amount NUMERIC(78,0) NOT NULL,
		merchant_net_amount NUMERIC(78,0) NOT NULL,status TEXT NOT NULL,created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
		source_balance_id TEXT NOT NULL DEFAULT '',destination_balance_id TEXT NOT NULL DEFAULT '',fee_balance_id TEXT NOT NULL DEFAULT ''
	);
	CREATE TABLE wallet_permissions(permission_key TEXT PRIMARY KEY,resource TEXT,action TEXT,description TEXT);
	CREATE TABLE wallet_role_permissions(role_key TEXT,permission_key TEXT REFERENCES wallet_permissions(permission_key),PRIMARY KEY(role_key,permission_key));
	CREATE TABLE wallet_security_audit(actor_user_id TEXT,action TEXT,target_type TEXT,target_id TEXT,correlation_id TEXT);
	INSERT INTO wallet_users(id,role,status) VALUES ('maker','admin','active'),('checker','admin','active'),('merchant-1','merchant','active');
	INSERT INTO wallet_merchants(user_id,status) VALUES ('merchant-1','active');
	INSERT INTO wallet_purchases(id,merchant_user_id,reference,currency,amount_precision,precise_amount,fee_amount,merchant_net_amount,status,created_at)
	VALUES ('purchase-1','merchant-1','purchase-ref-1','YER',2,10000,267,9733,'applied',now()-interval '2 minutes');
	INSERT INTO wallet_purchase_refunds(id,actor_user_id,reference,currency,amount_precision,precise_amount,fee_amount,merchant_net_amount,status,created_at)
	VALUES ('refund-1','merchant-1','refund-ref-1','YER',2,2000,53,1947,'applied',now()-interval '2 minutes');`
	if _, err := pool.Exec(ctx, ddl); err != nil {
		t.Fatalf("create isolated settlement schema: %v", err)
	}
	for _, migrationPath := range []string{"../../migrations/0038_merchant_settlement_batches.sql", "../../migrations/0041_merchant_settlement_reconciliation.sql", "../../migrations/0042_merchant_payout_orchestration.sql", "../../migrations/0043_merchant_beneficiary_onboarding.sql"} {
		migration := sql
		if migrationPath != "../../migrations/0038_merchant_settlement_batches.sql" {
			migrationBytes, readErr := os.ReadFile(migrationPath)
			if readErr != nil {
				t.Fatal(readErr)
			}
			migration = string(migrationBytes)
		}
		conn, acquireErr := pool.Acquire(ctx)
		if acquireErr != nil {
			t.Fatal(acquireErr)
		}
		_, migrationErr := conn.Exec(ctx, string(migration), pgx.QueryExecModeSimpleProtocol)
		conn.Release()
		if migrationErr != nil {
			t.Fatalf("apply settlement migration %s: %v", migrationPath, migrationErr)
		}
	}
	var permissions, adminGrants int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM wallet_permissions WHERE permission_key LIKE 'admin.merchant_settlements.%'").Scan(&permissions); err != nil || permissions != 4 {
		t.Fatalf("settlement permissions missing: count=%d err=%v", permissions, err)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM wallet_role_permissions WHERE role_key='admin' AND permission_key LIKE 'admin.merchant_settlements.%'").Scan(&adminGrants); err != nil || adminGrants != 4 {
		t.Fatalf("admin settlement grants missing: count=%d err=%v", adminGrants, err)
	}
	cutoff := time.Now().UTC().Add(-time.Minute)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO wallet_merchant_settlement_batches(
		id,merchant_user_id,currency,cutoff_at,amount_precision,gross_purchase_amount,purchase_fee_amount,merchant_net_purchase_amount,
		gross_refund_amount,refund_fee_amount,merchant_net_refund_amount,net_amount,idempotency_key,request_fingerprint,created_by)
		VALUES ('batch-1','merchant-1','YER',$1,2,10000,267,9733,2000,53,1947,7786,'settle-1',$2,'maker')`, cutoff, strings.Repeat("a", 64))
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert settlement batch: %v", err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO wallet_merchant_settlement_items(
		id,batch_id,source_type,source_id,source_reference,gross_amount,fee_amount,merchant_net_amount,signed_net_amount,amount_precision,currency,source_created_at)
		VALUES ('item-1','batch-1','purchase','purchase-1','purchase-ref-1',10000,267,9733,9733,2,'YER',(SELECT created_at FROM wallet_purchases WHERE id='purchase-1')),
		('item-2','batch-1','refund','refund-1','refund-ref-1',2000,53,1947,-1947,2,'YER',(SELECT created_at FROM wallet_purchase_refunds WHERE id='refund-1'))`)
	if err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("insert settlement items: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit balanced settlement batch: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE wallet_merchant_settlement_batches SET net_amount=1 WHERE id='batch-1'"); err == nil {
		t.Fatal("settlement batch financial totals must be immutable")
	}
	if _, err := pool.Exec(ctx, "UPDATE wallet_merchant_settlement_items SET merchant_net_amount=1 WHERE id='item-1'"); err == nil {
		t.Fatal("settlement item financial amounts must be immutable")
	}
	if _, err := pool.Exec(ctx, "UPDATE wallet_merchant_settlement_batches SET status='approved',approved_by='maker',approved_at=now() WHERE id='batch-1'"); err == nil {
		t.Fatal("settlement maker must not approve their own batch")
	}
	if _, err := pool.Exec(ctx, "UPDATE wallet_merchant_settlement_batches SET status='approved',approved_by='checker',approved_at=now() WHERE id='batch-1'"); err != nil {
		t.Fatalf("checker approval should succeed: %v", err)
	}
	evidenceTx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := evidenceTx.Exec(ctx, `INSERT INTO wallet_merchant_settlement_reconciliation_runs(
		id,batch_id,status,total_items,matched_items,exception_items,unknown_items,created_by)
		VALUES('run-1','batch-1','matched',2,2,0,0,'checker')`); err != nil {
		_ = evidenceTx.Rollback(ctx)
		t.Fatalf("append reconciliation run: %v", err)
	}
	if _, err := evidenceTx.Exec(ctx, `INSERT INTO wallet_merchant_settlement_reconciliation_items(
		id,run_id,settlement_item_id,source_type,source_id,source_reference,status,ledger_transaction_id,checked_at)
		VALUES('run-item-1','run-1','item-1','purchase','purchase-1','purchase-ref-1','matched','txn-purchase',now()),
		('run-item-2','run-1','item-2','refund','refund-1','refund-ref-1','matched','txn-refund',now())`); err != nil {
		_ = evidenceTx.Rollback(ctx)
		t.Fatalf("append reconciliation items: %v", err)
	}
	if err := evidenceTx.Commit(ctx); err != nil {
		t.Fatalf("commit reconciliation evidence: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE wallet_merchant_settlement_reconciliation_runs SET status='exception' WHERE id='run-1'"); err == nil {
		t.Fatal("reconciliation runs must be immutable")
	}
	if _, err := pool.Exec(ctx, "DELETE FROM wallet_merchant_settlement_reconciliation_items WHERE id='run-item-1'"); err == nil {
		t.Fatal("reconciliation items must be immutable")
	}
	if _, err := pool.Exec(ctx, "TRUNCATE wallet_merchant_settlement_reconciliation_items"); err == nil {
		t.Fatal("reconciliation evidence must reject truncate")
	}
	incomplete, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := incomplete.Exec(ctx, `INSERT INTO wallet_merchant_settlement_reconciliation_runs(
		id,batch_id,status,total_items,matched_items,exception_items,unknown_items,created_by)
		VALUES('run-incomplete','batch-1','matched',2,2,0,0,'checker')`); err != nil {
		_ = incomplete.Rollback(ctx)
		t.Fatal(err)
	}
	if _, err := incomplete.Exec(ctx, `INSERT INTO wallet_merchant_settlement_reconciliation_items(
		id,run_id,settlement_item_id,source_type,source_id,source_reference,status,ledger_transaction_id,checked_at)
		VALUES('run-incomplete-item','run-incomplete','item-1','purchase','purchase-1','purchase-ref-1','matched','txn-purchase',now())`); err != nil {
		_ = incomplete.Rollback(ctx)
		t.Fatal(err)
	}
	if err := incomplete.Commit(ctx); err == nil {
		t.Fatal("incomplete reconciliation run must fail deferred completeness validation")
	}
	if _, err := pool.Exec(ctx, "UPDATE wallet_merchant_settlement_batches SET status='cancelled',cancelled_at=now() WHERE id='batch-1'"); err == nil {
		t.Fatal("approved settlement batches must not be cancelled")
	}
	payoutStore := NewPostgresStore(pool)
	beneficiary, err := payoutStore.CreateBeneficiary(ctx, CreateBeneficiaryRequest{ActorID: "maker", MerchantUserID: "merchant-1", ProviderKey: "sandbox", ProviderReference: "token_ref_12345678", IdempotencyKey: "beneficiary-idem-1"})
	if err != nil || beneficiary.Status != "pending" {
		t.Fatalf("create pending beneficiary: %+v err=%v", beneficiary, err)
	}
	beneficiaryReplay, err := payoutStore.CreateBeneficiary(ctx, CreateBeneficiaryRequest{ActorID: "maker", MerchantUserID: "merchant-1", ProviderKey: "sandbox", ProviderReference: "token_ref_12345678", IdempotencyKey: "beneficiary-idem-1"})
	if err != nil || beneficiaryReplay.ID != beneficiary.ID {
		t.Fatalf("beneficiary idempotency replay: %+v err=%v", beneficiaryReplay, err)
	}
	if _, err = payoutStore.VerifyBeneficiary(ctx, VerifyBeneficiaryRequest{BeneficiaryID: beneficiary.ID, ActorID: "maker", VerificationMethod: "provider_confirmation", VerificationReference: "provider-case-0001"}); err == nil {
		t.Fatal("beneficiary maker must not verify own reference")
	}
	verifiedBeneficiary, err := payoutStore.VerifyBeneficiary(ctx, VerifyBeneficiaryRequest{BeneficiaryID: beneficiary.ID, ActorID: "checker", VerificationMethod: "provider_confirmation", VerificationReference: "provider-case-0001"})
	if err != nil || verifiedBeneficiary.Status != "verified" || verifiedBeneficiary.VerifiedBy != "checker" {
		t.Fatalf("independent beneficiary verification: %+v err=%v", verifiedBeneficiary, err)
	}
	beneficiaryEvents, err := payoutStore.ListBeneficiaryEvents(ctx, beneficiary.ID, 10)
	if err != nil || len(beneficiaryEvents) != 2 {
		t.Fatalf("beneficiary event history: %+v err=%v", beneficiaryEvents, err)
	}
	if _, err = pool.Exec(ctx, "UPDATE wallet_merchant_payout_beneficiaries SET provider_reference='replacement_token_123' WHERE id=$1", beneficiary.ID); err == nil {
		t.Fatal("beneficiary provider reference must be immutable")
	}
	if _, err = pool.Exec(ctx, "UPDATE wallet_merchant_beneficiary_events SET event_type='tampered' WHERE beneficiary_id=$1", beneficiary.ID); err == nil {
		t.Fatal("beneficiary history must be immutable")
	}
	if _, err = pool.Exec(ctx, "TRUNCATE wallet_merchant_beneficiary_events"); err == nil {
		t.Fatal("beneficiary history must reject truncate")
	}
	payout, err := payoutStore.CreatePayout(ctx, CreatePayoutRequest{ActorID: "maker", BatchID: "batch-1", BeneficiaryReference: beneficiary.ID, IdempotencyKey: "payout-idem-1"})
	if err != nil || payout.Status != "pending_approval" || payout.Amount != "7786" || payout.ReconciliationRunID != "run-1" {
		t.Fatalf("create payout request: payout=%+v err=%v", payout, err)
	}
	replayed, err := payoutStore.CreatePayout(ctx, CreatePayoutRequest{ActorID: "maker", BatchID: "batch-1", BeneficiaryReference: beneficiary.ID, IdempotencyKey: "payout-idem-1"})
	if err != nil || replayed.ID != payout.ID {
		t.Fatalf("payout idempotency replay: %+v err=%v", replayed, err)
	}
	if _, err := payoutStore.ApprovePayout(ctx, payout.ID, "maker"); err == nil {
		t.Fatal("payout maker must not approve their own request")
	}
	approvedPayout, err := payoutStore.ApprovePayout(ctx, payout.ID, "checker")
	if err != nil || approvedPayout.Status != "queued" || approvedPayout.ApprovedBy != "checker" {
		t.Fatalf("independent payout approval: %+v err=%v", approvedPayout, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE wallet_merchant_payouts SET status='processing' WHERE id=$1", payout.ID); err == nil {
		t.Fatal("payout execution must remain disabled")
	}
	if _, err := pool.Exec(ctx, "UPDATE wallet_merchant_payout_events SET event_type='tampered' WHERE payout_id=$1", payout.ID); err == nil {
		t.Fatal("payout event history must be immutable")
	}
	if _, err := pool.Exec(ctx, "TRUNCATE wallet_merchant_payout_events"); err == nil {
		t.Fatal("payout event history must reject truncate")
	}
	disabledBeneficiary, err := payoutStore.DisableBeneficiary(ctx, beneficiary.ID, "checker")
	if err != nil || disabledBeneficiary.Status != "disabled" {
		t.Fatalf("disable beneficiary reference: %+v err=%v", disabledBeneficiary, err)
	}
	finalBeneficiaryEvents, err := payoutStore.ListBeneficiaryEvents(ctx, beneficiary.ID, 10)
	if err != nil || len(finalBeneficiaryEvents) != 3 {
		t.Fatalf("beneficiary disable history: %+v err=%v", finalBeneficiaryEvents, err)
	}
}
