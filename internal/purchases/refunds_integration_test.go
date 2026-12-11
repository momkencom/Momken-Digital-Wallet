package purchases

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/fees"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/transfers"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPostgresRefundReservationsSerializeAndNeverExceedPurchaseAmount(t *testing.T) {
	dsn := os.Getenv("MOMKEN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set MOMKEN_TEST_DATABASE_URL to run PostgreSQL refund integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	admin, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("connect to isolated database: %v", err)
	}
	schema := fmt.Sprintf("wallet_refund_%d", time.Now().UnixNano())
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
	ddl := `CREATE TABLE wallet_purchases(
		id TEXT PRIMARY KEY, actor_user_id TEXT, idempotency_key TEXT, request_fingerprint CHAR(64),
		reference TEXT, source_wallet_id TEXT, merchant_user_id TEXT, merchant_point_id TEXT,
		point_number VARCHAR(12), source_balance_id TEXT, destination_balance_id TEXT,
		precise_amount NUMERIC(78,0), amount_precision BIGINT, currency_policy_version BIGINT,
		currency TEXT, description TEXT, status TEXT, blnk_transaction_id TEXT,
		created_at TIMESTAMPTZ DEFAULT now(), updated_at TIMESTAMPTZ DEFAULT now(),
		UNIQUE(actor_user_id,idempotency_key), UNIQUE(reference)
	);
	CREATE TABLE wallet_users(id TEXT PRIMARY KEY, role TEXT, status TEXT);
	CREATE TABLE wallet_merchants(user_id TEXT, status TEXT);
	CREATE TABLE wallet_merchant_points(id TEXT PRIMARY KEY, merchant_user_id TEXT, point_number TEXT, status TEXT);
	CREATE TABLE wallets(
		id TEXT PRIMARY KEY, owner_user_id TEXT, currency TEXT, status TEXT,
		provisioning_state TEXT, blnk_balance_id TEXT
	);
	CREATE TABLE wallet_currency_policies(currency VARCHAR(3), version BIGINT, PRIMARY KEY(currency,version));
	CREATE TABLE wallet_security_audit(
		actor_user_id TEXT, action TEXT, target_type TEXT, target_id TEXT, correlation_id TEXT
	);
	CREATE TABLE wallet_permissions(permission_key TEXT PRIMARY KEY,resource TEXT,action TEXT,description TEXT);
	CREATE TABLE wallet_role_permissions(role_key TEXT,permission_key TEXT REFERENCES wallet_permissions(permission_key),PRIMARY KEY(role_key,permission_key));`

	if _, err := pool.Exec(ctx, ddl); err != nil {
		t.Fatalf("create isolated refund schema: %v", err)
	}
	if _, err := pool.Exec(ctx, "INSERT INTO wallet_currency_policies(currency,version) VALUES ('YER',3)"); err != nil {
		t.Fatal(err)
	}
	migrationSQL, err := os.ReadFile("../../migrations/0035_merchant_purchase_refunds.sql")
	if err != nil {
		t.Fatalf("read purchase refund migration: %v", err)
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, migrationErr := conn.Exec(ctx, string(migrationSQL), pgx.QueryExecModeSimpleProtocol)
	conn.Release()
	if migrationErr != nil {
		t.Fatalf("apply purchase refund migration in isolated schema: %v", migrationErr)
	}
	_, err = pool.Exec(ctx, `
		INSERT INTO wallet_users(id,role,status) VALUES ('customer-1','customer','active'),('merchant-1','merchant','active');
		INSERT INTO wallet_merchants(user_id,status) VALUES ('merchant-1','active');
		INSERT INTO wallet_merchant_points(id,merchant_user_id,point_number,status) VALUES ('point-1','merchant-1','123456','active');
		INSERT INTO wallet_purchases(id,actor_user_id,merchant_user_id,source_wallet_id,source_balance_id,destination_balance_id,precise_amount,amount_precision,currency_policy_version,currency,status)
		VALUES ('purchase-1','customer-1','merchant-1','customer-wallet','bln-customer','bln-merchant',10000,2,3,'YER','applied');
		INSERT INTO wallets(id,owner_user_id,currency,status,provisioning_state,blnk_balance_id) VALUES
		('merchant-wallet','merchant-1','YER','active','ready','bln-merchant'),
		('customer-wallet','customer-1','YER','active','ready','bln-customer');
	`)
	if err != nil {
		t.Fatalf("seed original purchase: %v", err)
	}
	feeMigration, err := os.ReadFile("../../migrations/0036_merchant_fee_policies.sql")
	if err != nil {
		t.Fatalf("read merchant fee migration: %v", err)
	}
	conn, err = pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, feeMigrationErr := conn.Exec(ctx, string(feeMigration), pgx.QueryExecModeSimpleProtocol)
	conn.Release()
	if feeMigrationErr != nil {
		t.Fatalf("apply merchant fee migration in isolated schema: %v", feeMigrationErr)
	}
	refundFeeMigration, err := os.ReadFile("../../migrations/0037_purchase_refund_fee_allocation.sql")
	if err != nil {
		t.Fatalf("read refund fee migration: %v", err)
	}
	conn, err = pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, refundFeeMigrationErr := conn.Exec(ctx, string(refundFeeMigration), pgx.QueryExecModeSimpleProtocol)
	conn.Release()
	if refundFeeMigrationErr != nil {
		t.Fatalf("apply refund fee migration: %v", refundFeeMigrationErr)
	}
	feePolicyStore := fees.NewPostgresStore(pool)
	feeDraft, err := feePolicyStore.CreateDraft(ctx, fees.Policy{
		Currency: "YER", Enabled: true, RateBPS: 267, FixedAmount: "0",
		MinAmount: "0", MaxAmount: "0", RoundingMode: fees.RoundingFloor,
		PlatformBalanceID: "bln-fees", Status: "draft", CreatedBy: "customer-1",
	})
	if err != nil {
		t.Fatalf("create fee policy fixture: %v", err)
	}
	if _, err := feePolicyStore.Approve(ctx, "YER", feeDraft.Version, "merchant-1", time.Now().UTC()); err != nil {
		t.Fatalf("approve fee policy fixture: %v", err)
	}
	purchaseStore := NewPostgresStore(pool)
	purchaseCandidate := transfers.Transfer{
		ID: "purchase-fee-1", ActorID: "customer-1", IdempotencyKey: "purchase-fee-key",
		RequestFingerprint: strings.Repeat("a", 64), Reference: "wallet_purchase_fee_1",
		SourceWalletID: "customer-wallet", DestinationWalletID: "123456",
		SourceBalanceID: "bln-customer", DestinationBalanceID: "bln-merchant",
		Amount: "10000", Precision: 2, CurrencyPolicyVersion: 3, Currency: "YER",
		Status: transfers.StatusInitiating, FeeAmount: "267", MerchantNetAmount: "9733",
		FeePolicyVersion: feeDraft.Version, FeeBalanceID: "bln-fees",
	}
	purchaseReserved, purchaseCreated, err := purchaseStore.Reserve(ctx, purchaseCandidate)
	if err != nil || !purchaseCreated || purchaseReserved.FeeAmount != "267" || purchaseReserved.MerchantNetAmount != "9733" || purchaseReserved.FeePolicyVersion != feeDraft.Version {
		t.Fatalf("purchase fee allocation was not durably reserved: %+v created=%t err=%v", purchaseReserved, purchaseCreated, err)
	}
	if err := purchaseStore.Update(ctx, purchaseReserved.ID, transfers.StatusApplied, "blnk-purchase-fee"); err != nil {
		t.Fatalf("mark fee purchase applied: %v", err)
	}
	replayCandidate := purchaseCandidate
	replayCandidate.ID, replayCandidate.FeeAmount, replayCandidate.MerchantNetAmount, replayCandidate.FeeBalanceID = "purchase-fee-2", "500", "9500", "bln-fees-other"
	replayedPurchase, wasCreated, err := purchaseStore.Reserve(ctx, replayCandidate)
	if err != nil || wasCreated || replayedPurchase.ID != purchaseReserved.ID || replayedPurchase.FeeAmount != "267" || replayedPurchase.MerchantNetAmount != "9733" {
		t.Fatalf("purchase retry must replay original immutable fee allocation: %+v created=%t err=%v", replayedPurchase, wasCreated, err)
	}

	// Exercise the boundary where a later partial refund is funded entirely by
	// the platform fee balance and therefore has no merchant source leg.
	feeOnlyPolicy, err := feePolicyStore.CreateDraft(ctx, fees.Policy{
		Currency: "YER", Enabled: true, RateBPS: 9999, FixedAmount: "0",
		MinAmount: "0", MaxAmount: "0", RoundingMode: fees.RoundingFloor,
		PlatformBalanceID: "bln-fees", Status: "draft", CreatedBy: "customer-1",
	})
	if err != nil {
		t.Fatalf("create fee-only refund policy fixture: %v", err)
	}
	if _, err := feePolicyStore.Approve(ctx, "YER", feeOnlyPolicy.Version, "merchant-1", time.Now().UTC()); err != nil {
		t.Fatalf("approve fee-only refund policy fixture: %v", err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO wallet_purchases(
		id,actor_user_id,idempotency_key,request_fingerprint,reference,source_wallet_id,merchant_user_id,merchant_point_id,
		point_number,source_balance_id,destination_balance_id,precise_amount,amount_precision,currency_policy_version,
		currency,description,status,fee_amount,merchant_net_amount,fee_policy_version,fee_balance_id
	) VALUES('purchase-fee-only','customer-1','purchase-fee-only-key',$1,'wallet_purchase_fee_only','customer-wallet',
		'merchant-1','point-1','123456','bln-customer','bln-merchant',10000,2,3,'YER','fee-only refund fixture',
		'applied',9999,1,$2,'bln-fees')`, strings.Repeat("f", 64), feeOnlyPolicy.Version)
	if err != nil {
		t.Fatalf("seed fee-only refund purchase: %v", err)
	}

	authorizer := NewRefundAuthorizer(pool)
	merchantBalance, customerBalance, err := authorizer.ResolveBalances(ctx, "merchant-1", "merchant-wallet", "purchase-fee-1", "YER")
	if err != nil || merchantBalance != "bln-merchant" || customerBalance != "bln-customer" {
		t.Fatalf("refund authorizer must resolve original merchant/customer balances: merchant=%q customer=%q err=%v", merchantBalance, customerBalance, err)
	}
	if _, _, err := authorizer.ResolveBalances(ctx, "other-merchant", "merchant-wallet", "purchase-1", "YER"); !errors.Is(err, transfers.ErrUnauthorized) {
		t.Fatalf("refund authorizer must deny another merchant: %v", err)
	}
	store := NewRefundStore(pool)
	firstFeeOnly := transfers.Transfer{
		ID: "refund-fee-only-first", ActorID: "merchant-1", IdempotencyKey: "refund-fee-only-first-key",
		RequestFingerprint: strings.Repeat("1", 64), Reference: "purchase_refund_" + strings.Repeat("1", 32),
		SourceWalletID: "merchant-wallet", DestinationWalletID: "purchase-fee-only",
		SourceBalanceID: "bln-merchant", DestinationBalanceID: "bln-customer", Amount: "1",
		Precision: 2, CurrencyPolicyVersion: 1, Currency: "YER", Status: transfers.StatusInitiating,
	}
	firstFeeOnlyResult, created, err := store.Reserve(ctx, firstFeeOnly)
	if err != nil || !created || firstFeeOnlyResult.FeeAmount != "0" || firstFeeOnlyResult.MerchantNetAmount != "1" {
		t.Fatalf("first tiny refund must allocate the remaining merchant net: %+v created=%t err=%v", firstFeeOnlyResult, created, err)
	}
	finalFeeOnly := firstFeeOnly
	finalFeeOnly.ID, finalFeeOnly.IdempotencyKey, finalFeeOnly.RequestFingerprint = "refund-fee-only-final", "refund-fee-only-final-key", strings.Repeat("2", 64)
	finalFeeOnly.Reference, finalFeeOnly.Amount = "purchase_refund_"+strings.Repeat("2", 32), "9999"
	finalFeeOnlyResult, created, err := store.Reserve(ctx, finalFeeOnly)
	if err != nil || !created || finalFeeOnlyResult.FeeAmount != "9999" || finalFeeOnlyResult.MerchantNetAmount != "0" ||
		len(finalFeeOnlyResult.SourceLegs) != 1 || finalFeeOnlyResult.SourceLegs[0].BalanceID != "bln-fees" || finalFeeOnlyResult.SourceLegs[0].PreciseAmount.String() != "9999" {
		t.Fatalf("final fee-only refund must debit the fee balance alone: %+v created=%t err=%v", finalFeeOnlyResult, created, err)
	}
	replayedFeeOnly, created, err := store.Reserve(ctx, finalFeeOnly)
	if err != nil || created || replayedFeeOnly.ID != finalFeeOnlyResult.ID || len(replayedFeeOnly.SourceLegs) != 1 || replayedFeeOnly.SourceLegs[0].BalanceID != "bln-fees" {
		t.Fatalf("replayed fee-only refund must reconstruct its single source leg: %+v created=%t err=%v", replayedFeeOnly, created, err)
	}

	candidates := []transfers.Transfer{
		{ID: "refund-a", ActorID: "merchant-1", IdempotencyKey: "refund-key-a", RequestFingerprint: strings.Repeat("a", 64), Reference: "purchase_refund_" + strings.Repeat("a", 32), SourceWalletID: "merchant-wallet", DestinationWalletID: "purchase-fee-1", SourceBalanceID: "bln-merchant", DestinationBalanceID: "bln-customer", Amount: "6000", Precision: 2, CurrencyPolicyVersion: 1, Currency: "YER", Status: transfers.StatusInitiating},
		{ID: "refund-b", ActorID: "merchant-1", IdempotencyKey: "refund-key-b", RequestFingerprint: strings.Repeat("b", 64), Reference: "purchase_refund_" + strings.Repeat("b", 32), SourceWalletID: "merchant-wallet", DestinationWalletID: "purchase-fee-1", SourceBalanceID: "bln-merchant", DestinationBalanceID: "bln-customer", Amount: "6000", Precision: 2, CurrencyPolicyVersion: 1, Currency: "YER", Status: transfers.StatusInitiating},
	}
	type outcome struct {
		candidate transfers.Transfer
		result    transfers.Transfer
		created   bool
		err       error
	}
	start := make(chan struct{})
	results := make(chan outcome, 2)
	var wg sync.WaitGroup
	for _, candidate := range candidates {
		candidate := candidate
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			result, created, reserveErr := store.Reserve(ctx, candidate)
			results <- outcome{candidate: candidate, result: result, created: created, err: reserveErr}
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	var successful *outcome
	rejected := 0
	for result := range results {
		if result.err == nil && result.created {
			copy := result
			successful = &copy
			continue
		}
		if errors.Is(result.err, ErrRefundLimitExceeded) {
			rejected++
			continue
		}
		t.Fatalf("unexpected concurrent refund reservation result: %+v", result)
	}
	if successful == nil || rejected != 1 {
		t.Fatalf("exactly one 6,000 refund should reserve against a 10,000 purchase: successful=%+v rejected=%d", successful, rejected)
	}
	if successful.result.CurrencyPolicyVersion != 3 {
		t.Fatalf("refund must retain the original purchase policy version, got %d", successful.result.CurrencyPolicyVersion)
	}
	if successful.result.FeeAmount != "160" || successful.result.MerchantNetAmount != "5840" || len(successful.result.SourceLegs) != 2 ||
		successful.result.SourceLegs[0].BalanceID != "bln-merchant" || successful.result.SourceLegs[0].PreciseAmount.String() != "5840" ||
		successful.result.SourceLegs[1].BalanceID != "bln-fees" || successful.result.SourceLegs[1].PreciseAmount.String() != "160" {
		t.Fatalf("partial refund must reverse merchant proceeds and platform fee atomically: %+v", successful.result)
	}
	precisionMismatch := candidates[0]
	precisionMismatch.ID = "refund-precision-mismatch"
	precisionMismatch.IdempotencyKey = "refund-precision-mismatch"
	precisionMismatch.RequestFingerprint = strings.Repeat("e", 64)
	precisionMismatch.Reference = "purchase_refund_" + strings.Repeat("e", 32)
	precisionMismatch.Precision = 3
	precisionMismatch.Amount = "1"
	if _, _, err := store.Reserve(ctx, precisionMismatch); !errors.Is(err, ErrRefundPolicyMismatch) {
		t.Fatalf("refund with changed precision must fail closed: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE wallet_purchase_refunds SET precise_amount=1 WHERE id=$1", successful.result.ID); err == nil {
		t.Fatal("refund financial amount must be immutable")
	}
	if _, err := pool.Exec(ctx, "UPDATE wallet_purchase_refunds SET fee_amount=1 WHERE id=$1", successful.result.ID); err == nil {
		t.Fatal("refund fee allocation must be immutable")
	}
	if _, err := pool.Exec(ctx, "DELETE FROM wallet_purchase_refunds WHERE id=$1", successful.result.ID); err == nil {
		t.Fatal("refund ledger record must not be deletable")
	}
	if err := store.Update(ctx, successful.result.ID, transfers.StatusPending, "blnk-refund-id"); err != nil {
		t.Fatalf("initiating refund may move to pending: %v", err)
	}
	if err := store.Update(ctx, successful.result.ID, transfers.StatusApplied, "blnk-refund-id"); err != nil {
		t.Fatalf("pending refund may become applied: %v", err)
	}
	if err := store.Update(ctx, successful.result.ID, transfers.StatusPending, ""); !errors.Is(err, transfers.ErrInvalidStatusTransition) {
		t.Fatalf("applied refund must be terminal: %v", err)
	}
	if _, err := pool.Exec(ctx, "UPDATE wallet_purchase_refunds SET status='pending' WHERE id=$1", successful.result.ID); err == nil {
		t.Fatal("database trigger must prevent terminal refund status regression")
	}
	replayed, created, err := store.Reserve(ctx, successful.candidate)
	if err != nil || created || replayed.ID != successful.result.ID {
		t.Fatalf("same idempotency key must replay the original reservation: %+v created=%t err=%v", replayed, created, err)
	}
	second := transfers.Transfer{
		ID: "refund-c", ActorID: "merchant-1", IdempotencyKey: "refund-key-c",
		RequestFingerprint: strings.Repeat("c", 64), Reference: "purchase_refund_" + strings.Repeat("c", 32),
		SourceWalletID: "merchant-wallet", DestinationWalletID: "purchase-fee-1",
		SourceBalanceID: "bln-merchant", DestinationBalanceID: "bln-customer",
		Amount: "4000", Precision: 2, CurrencyPolicyVersion: 1, Currency: "YER", Status: transfers.StatusInitiating,
	}
	secondRefund, created, err := store.Reserve(ctx, second)
	if err != nil || !created {
		t.Fatalf("remaining 4,000 should be refundable: created=%t err=%v", created, err)
	}
	if secondRefund.FeeAmount != "107" || secondRefund.MerchantNetAmount != "3893" {
		t.Fatalf("final partial refund must reverse exact remaining fee: %+v", secondRefund)
	}
	third := second
	third.ID, third.IdempotencyKey, third.Reference, third.Amount = "refund-d", "refund-key-d", "purchase_refund_"+strings.Repeat("d", 32), "1"
	if _, _, err := store.Reserve(ctx, third); !errors.Is(err, ErrRefundLimitExceeded) {
		t.Fatalf("refund beyond original purchase total must be rejected: %v", err)
	}
	var count int
	var total string
	if err := pool.QueryRow(ctx, "SELECT count(*),sum(precise_amount)::text FROM wallet_purchase_refunds WHERE purchase_id='purchase-fee-1'").Scan(&count, &total); err != nil {
		t.Fatal(err)
	}
	if count != 2 || total != "10000" {
		t.Fatalf("refund reservations must stay within original purchase amount: count=%d total=%s", count, total)
	}

	_, err = pool.Exec(ctx, `INSERT INTO wallet_purchases(id,actor_user_id,merchant_user_id,source_wallet_id,source_balance_id,destination_balance_id,precise_amount,amount_precision,currency_policy_version,currency,status,fee_amount,merchant_net_amount)
		VALUES ('purchase-2','customer-1','merchant-1','customer-wallet','bln-customer','bln-merchant',10000,2,3,'YER','applied',0,10000)`)
	if err != nil {
		t.Fatal(err)
	}
	sameKeyCandidates := []transfers.Transfer{
		{ID: "refund-same-a", ActorID: "merchant-1", IdempotencyKey: "same-refund-key", RequestFingerprint: strings.Repeat("d", 64), Reference: "purchase_refund_" + strings.Repeat("e", 32), SourceWalletID: "merchant-wallet", DestinationWalletID: "purchase-2", SourceBalanceID: "bln-merchant", DestinationBalanceID: "bln-customer", Amount: "10000", Precision: 2, CurrencyPolicyVersion: 1, Currency: "YER", Status: transfers.StatusInitiating},
		{ID: "refund-same-b", ActorID: "merchant-1", IdempotencyKey: "same-refund-key", RequestFingerprint: strings.Repeat("d", 64), Reference: "purchase_refund_" + strings.Repeat("f", 32), SourceWalletID: "merchant-wallet", DestinationWalletID: "purchase-2", SourceBalanceID: "bln-merchant", DestinationBalanceID: "bln-customer", Amount: "10000", Precision: 2, CurrencyPolicyVersion: 1, Currency: "YER", Status: transfers.StatusInitiating},
	}
	type sameKeyResult struct {
		item    transfers.Transfer
		created bool
		err     error
	}
	sameKeyResults := make(chan sameKeyResult, 2)
	startSameKey := make(chan struct{})
	for _, candidate := range sameKeyCandidates {
		candidate := candidate
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-startSameKey
			item, wasCreated, reserveErr := store.Reserve(ctx, candidate)
			sameKeyResults <- sameKeyResult{item: item, created: wasCreated, err: reserveErr}
		}()
	}
	close(startSameKey)
	wg.Wait()
	close(sameKeyResults)
	var replayID string
	createdCount := 0
	for result := range sameKeyResults {
		if result.err != nil {
			t.Fatalf("same-key concurrent replay must not fail: %v", result.err)
		}
		if replayID == "" {
			replayID = result.item.ID
		} else if result.item.ID != replayID {
			t.Fatalf("same idempotency key created two refund IDs: %q and %q", replayID, result.item.ID)
		}
		if result.created {
			createdCount++
		}
	}
	if createdCount != 1 {
		t.Fatalf("same idempotency key must create one durable refund, got %d", createdCount)
	}
}
