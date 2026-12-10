package settlements

import (
	"context"
	"errors"
	"math/big"
	"testing"
	"time"

	blnkgo "github.com/blnkfinance/blnk-go"

	ledgerclient "github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/ledger"
)

type fakeReconciliationRepository struct {
	*fakeStore
	batch   Batch
	sources []ReconciliationSource
	saved   ReconciliationRun
	items   []ReconciliationItem
}

func (f *fakeReconciliationRepository) LoadReconciliationSources(context.Context, string) (Batch, []ReconciliationSource, error) {
	return f.batch, f.sources, nil
}
func (f *fakeReconciliationRepository) SaveReconciliationRun(_ context.Context, run ReconciliationRun, items []ReconciliationItem) (ReconciliationRun, error) {
	f.saved, f.items = run, append([]ReconciliationItem(nil), items...)
	return run, nil
}
func (f *fakeReconciliationRepository) ListReconciliationRuns(context.Context, string, int) ([]ReconciliationRun, error) {
	return []ReconciliationRun{f.saved}, nil
}
func (f *fakeReconciliationRepository) GetReconciliationRun(context.Context, string, string) (ReconciliationRun, []ReconciliationItem, error) {
	return f.saved, f.items, nil
}

type fakeSettlementLedger struct {
	transactions map[string]*blnkgo.Transaction
	errors       map[string]error
	calls        []string
}

func (f *fakeSettlementLedger) GetTransactionByReference(reference string) (*blnkgo.Transaction, error) {
	f.calls = append(f.calls, reference)
	if err := f.errors[reference]; err != nil {
		return nil, err
	}
	return f.transactions[reference], nil
}

func TestReconcileApprovedBatchMatchesPurchaseAndFeeAwareRefund(t *testing.T) {
	repository := &fakeReconciliationRepository{
		fakeStore: &fakeStore{},
		batch:     Batch{ID: "batch-1", Status: "approved", Currency: "YER", AmountPrecision: 2, NetAmount: "7786"},
		sources: []ReconciliationSource{
			{Item: Item{ID: "item-purchase", BatchID: "batch-1", AllocationStatus: "allocated", SourceType: "purchase", SourceID: "purchase-1", SourceReference: "purchase-ref", GrossAmount: "10000", FeeAmount: "0", MerchantNetAmount: "10000", AmountPrecision: 2, Currency: "YER"}, SourceBalanceID: "customer-balance", DestinationBalanceID: "merchant-balance", SourceStatus: "applied", StoredReference: "purchase-ref"},
			{Item: Item{ID: "item-refund", BatchID: "batch-1", AllocationStatus: "allocated", SourceType: "refund", SourceID: "refund-1", SourceReference: "refund-ref", GrossAmount: "2000", FeeAmount: "53", MerchantNetAmount: "1947", AmountPrecision: 2, Currency: "YER"}, SourceBalanceID: "merchant-balance", DestinationBalanceID: "customer-balance", FeeBalanceID: "fee-balance", SourceStatus: "applied", StoredReference: "refund-ref"},
		},
	}
	ledger := &fakeSettlementLedger{transactions: map[string]*blnkgo.Transaction{
		"purchase-ref_commit": {ParentTransaction: blnkgo.ParentTransaction{Reference: "purchase-ref_commit", PreciseAmount: big.NewInt(10000), Precision: 2, Currency: "YER", Source: "customer-balance", Destination: "merchant-balance", Status: blnkgo.PryTransactionStatus("APPLIED")}, TransactionID: "txn-purchase"},
		"refund-ref_commit":   {ParentTransaction: blnkgo.ParentTransaction{Reference: "refund-ref_commit", PreciseAmount: big.NewInt(2000), Precision: 2, Currency: "YER", Destination: "customer-balance", Sources: []blnkgo.Source{{Identifier: "merchant-balance", PreciseDistribution: "1947"}, {Identifier: "fee-balance", PreciseDistribution: "53"}}, Status: blnkgo.PryTransactionStatus("APPLIED")}, TransactionID: "txn-refund"},
	}}
	service := NewServiceWithLedger(repository, ledger, fixedClock{now: time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)})
	run, err := service.ReconcileBatch(context.Background(), "batch-1", "checker-1")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "matched" || run.TotalItems != 2 || run.MatchedItems != 2 || run.ExceptionItems != 0 || run.UnknownItems != 0 {
		t.Fatalf("unexpected reconciliation summary: %+v", run)
	}
	if len(repository.items) != 2 || repository.items[0].Status != "matched" || repository.items[1].Status != "matched" {
		t.Fatalf("every source item must have a durable matched result: %+v", repository.items)
	}
	if len(ledger.calls) != 2 || ledger.calls[0] != "purchase-ref_commit" || ledger.calls[1] != "refund-ref_commit" {
		t.Fatalf("reconciliation must use stable commit references: %#v", ledger.calls)
	}
}

func TestReconcileBatchClassifiesMissingMismatchAndUnknownEvidence(t *testing.T) {
	repository := &fakeReconciliationRepository{fakeStore: &fakeStore{}, batch: Batch{ID: "batch-2", Status: "approved", Currency: "YER", AmountPrecision: 2}, sources: []ReconciliationSource{
		{Item: Item{ID: "missing", BatchID: "batch-2", AllocationStatus: "allocated", SourceType: "purchase", SourceReference: "missing-ref", GrossAmount: "100", FeeAmount: "0", MerchantNetAmount: "100", AmountPrecision: 2, Currency: "YER"}, SourceBalanceID: "customer", DestinationBalanceID: "merchant", SourceStatus: "applied", StoredReference: "missing-ref"},
		{Item: Item{ID: "mismatch", BatchID: "batch-2", AllocationStatus: "allocated", SourceType: "purchase", SourceReference: "wrong-ref", GrossAmount: "100", FeeAmount: "0", MerchantNetAmount: "100", AmountPrecision: 2, Currency: "YER"}, SourceBalanceID: "customer", DestinationBalanceID: "merchant", SourceStatus: "applied", StoredReference: "wrong-ref"},
		{Item: Item{ID: "unknown", BatchID: "batch-2", AllocationStatus: "allocated", SourceType: "purchase", SourceReference: "unknown-ref", GrossAmount: "100", FeeAmount: "0", MerchantNetAmount: "100", AmountPrecision: 2, Currency: "YER"}, SourceBalanceID: "customer", DestinationBalanceID: "merchant", SourceStatus: "applied", StoredReference: "unknown-ref"},
	}}
	ledger := &fakeSettlementLedger{
		transactions: map[string]*blnkgo.Transaction{
			"wrong-ref_commit": {ParentTransaction: blnkgo.ParentTransaction{Reference: "wrong-ref_commit", PreciseAmount: big.NewInt(99), Precision: 2, Currency: "YER", Source: "customer", Destination: "merchant", Status: blnkgo.PryTransactionStatus("APPLIED")}, TransactionID: "txn-wrong"},
		},
		errors: map[string]error{
			"missing-ref_commit": ledgerclient.ErrTransactionNotFound,
			"missing-ref":        ledgerclient.ErrTransactionNotFound,
			"unknown-ref_commit": errors.New("ledger timeout"),
			"unknown-ref":        errors.New("ledger timeout"),
		},
	}
	service := NewServiceWithLedger(repository, ledger, fixedClock{now: time.Now().UTC()})
	run, err := service.ReconcileBatch(context.Background(), "batch-2", "checker-1")
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != "exception" || run.TotalItems != 3 || run.MatchedItems != 0 || run.ExceptionItems != 2 || run.UnknownItems != 1 {
		t.Fatalf("missing/mismatch/unknown must be distinguished: %+v", run)
	}
	if repository.items[0].Status != "missing" || repository.items[1].Status != "mismatch" || repository.items[2].Status != "unknown" {
		t.Fatalf("unexpected item classifications: %+v", repository.items)
	}
}

func TestReconcileBatchRequiresApprovalAndConfiguredLedger(t *testing.T) {
	repository := &fakeReconciliationRepository{fakeStore: &fakeStore{}, batch: Batch{ID: "batch-3", Status: "draft"}, sources: []ReconciliationSource{{Item: Item{ID: "item-1"}}}}
	service := NewServiceWithLedger(repository, &fakeSettlementLedger{}, fixedClock{now: time.Now().UTC()})
	if _, err := service.ReconcileBatch(context.Background(), "batch-3", "checker"); !errors.Is(err, ErrInvalidState) {
		t.Fatalf("draft batch must not be reconciled for payout, got %v", err)
	}
	service = NewServiceWithLedger(repository, nil, fixedClock{now: time.Now().UTC()})
	if _, err := service.ReconcileBatch(context.Background(), "batch-3", "checker"); !errors.Is(err, ErrReconciliationUnavailable) {
		t.Fatalf("missing ledger client must fail closed, got %v", err)
	}
}
