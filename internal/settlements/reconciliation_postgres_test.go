package settlements

import (
	"context"
	"math/big"
	"testing"
	"time"

	blnkgo "github.com/blnkfinance/blnk-go"
)

func TestPostgresSettlementReconciliationPersistsAppendOnlyEvidence(t *testing.T) {
	pool, cutoff := newSettlementStoreTestPool(t)
	defer pool.Close()
	store := NewPostgresStore(pool)
	batch, created, err := store.CreateBatch(context.Background(), CreateRequest{
		ActorID: "maker", MerchantUserID: "merchant-1", Currency: "YER", CutoffAt: cutoff, IdempotencyKey: "reconcile-batch-1",
	})
	if err != nil || !created {
		t.Fatalf("create batch: %+v created=%t err=%v", batch, created, err)
	}
	if _, err := store.ApproveBatch(context.Background(), batch.ID, "checker"); err != nil {
		t.Fatalf("approve batch: %v", err)
	}
	ledger := &fakeSettlementLedger{transactions: map[string]*blnkgo.Transaction{
		"ref-p1_commit": {ParentTransaction: blnkgo.ParentTransaction{Reference: "ref-p1_commit", PreciseAmount: big.NewInt(10000), Precision: 2, Currency: "YER", Source: "customer-balance-1", Destinations: []blnkgo.Source{{Identifier: "merchant-balance-1", PreciseDistribution: "9733"}, {Identifier: "fee-balance-1", PreciseDistribution: "267"}}, Status: blnkgo.PryTransactionStatus("APPLIED")}, TransactionID: "txn-p1"},
		"ref-p2_commit": {ParentTransaction: blnkgo.ParentTransaction{Reference: "ref-p2_commit", PreciseAmount: big.NewInt(5000), Precision: 2, Currency: "YER", Source: "customer-balance-2", Destinations: []blnkgo.Source{{Identifier: "merchant-balance-1", PreciseDistribution: "4867"}, {Identifier: "fee-balance-1", PreciseDistribution: "133"}}, Status: blnkgo.PryTransactionStatus("APPLIED")}, TransactionID: "txn-p2"},
		"ref-r1_commit": {ParentTransaction: blnkgo.ParentTransaction{Reference: "ref-r1_commit", PreciseAmount: big.NewInt(2000), Precision: 2, Currency: "YER", Destination: "customer-balance-1", Sources: []blnkgo.Source{{Identifier: "merchant-balance-1", PreciseDistribution: "1947"}, {Identifier: "fee-balance-1", PreciseDistribution: "53"}}, Status: blnkgo.PryTransactionStatus("APPLIED")}, TransactionID: "txn-r1"},
	}}
	service := NewServiceWithLedger(store, ledger, fixedClock{now: time.Now().UTC()})
	run, err := service.ReconcileBatch(context.Background(), batch.ID, "checker")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "matched" || run.TotalItems != 3 || run.MatchedItems != 3 || run.ExceptionItems != 0 || run.UnknownItems != 0 {
		t.Fatalf("unexpected persisted reconciliation run: %+v", run)
	}
	loaded, items, err := service.GetReconciliationRun(context.Background(), batch.ID, run.ID)
	if err != nil || loaded.ID != run.ID || len(items) != 3 {
		t.Fatalf("load reconciliation evidence: run=%+v items=%d err=%v", loaded, len(items), err)
	}
	for _, item := range items {
		if item.Status != "matched" || item.ReasonCode != "" || item.LedgerTransactionID == "" {
			t.Fatalf("matched evidence must retain ledger identity: %+v", item)
		}
	}
	if _, err := pool.Exec(context.Background(), `UPDATE wallet_merchant_settlement_reconciliation_runs SET status='exception' WHERE id=$1`, run.ID); err == nil {
		t.Fatal("reconciliation run must be immutable")
	}
	if _, err := pool.Exec(context.Background(), `DELETE FROM wallet_merchant_settlement_reconciliation_items WHERE run_id=$1`, run.ID); err == nil {
		t.Fatal("reconciliation item evidence must be append-only")
	}
	second, err := service.ReconcileBatch(context.Background(), batch.ID, "checker")
	if err != nil || second.ID == run.ID {
		t.Fatalf("reconciliation rerun must append a new evidence record: first=%s second=%s err=%v", run.ID, second.ID, err)
	}
	listed, err := service.ListReconciliationRuns(context.Background(), batch.ID, 10)
	if err != nil || len(listed) != 2 {
		t.Fatalf("reconciliation history should retain both runs: %#v err=%v", listed, err)
	}
}
