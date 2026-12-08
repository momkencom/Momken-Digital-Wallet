package transfers

import (
	"context"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"

	blnkgo "github.com/blnkfinance/blnk-go"
)

type reconciliationStore struct {
	items   []Transfer
	updates []Transfer
}

func (s *reconciliationStore) ListReconciliation(context.Context, int) ([]Transfer, error) {
	return s.items, nil
}
func (s *reconciliationStore) GetReconciliation(_ context.Context, id string) (Transfer, bool, error) {
	for _, item := range s.items {
		if item.ID == id {
			return item, true, nil
		}
	}
	return Transfer{}, false, nil
}
func (s *reconciliationStore) SaveReconciled(_ context.Context, t Transfer) error {
	s.updates = append(s.updates, t)
	return nil
}

type reconciliationLedger struct {
	txns map[string]*blnkgo.Transaction
	err  error
}

func (l *reconciliationLedger) GetTransactionByReference(ref string) (*blnkgo.Transaction, error) {
	if l.err != nil {
		return nil, l.err
	}
	return l.txns[ref], nil
}

func TestReconcileTransferUsesCommitReferenceAndOnlyPersistsFinalStates(t *testing.T) {
	store := &reconciliationStore{items: []Transfer{{ID: "tr1", Reference: "wallet_ref", Status: StatusUnknown, Amount: "1000", Precision: 2, Currency: "YER", SourceBalanceID: "source-1", DestinationBalanceID: "destination-1"}}}
	ledger := &reconciliationLedger{txns: map[string]*blnkgo.Transaction{"wallet_ref_commit": {ParentTransaction: blnkgo.ParentTransaction{Reference: "wallet_ref_commit", Status: "APPLIED", PreciseAmount: big.NewInt(1000), Precision: 2, Currency: "YER", Source: "source-1", Destination: "destination-1"}, TransactionID: "txn-1"}}}
	svc := NewReconciliationService(store, ledger)
	result, err := svc.Reconcile(context.Background(), "tr1")
	if err != nil || result.Status != StatusApplied || len(store.updates) != 1 || store.updates[0].BlnkTransactionID != "txn-1" {
		t.Fatalf("expected commit transaction to reconcile applied: %+v %v %+v", result, err, store.updates)
	}
}
func TestReconcileTransferLeavesAmbiguousLedgerStateUnknown(t *testing.T) {
	store := &reconciliationStore{items: []Transfer{{ID: "tr1", Reference: "wallet_ref", Status: StatusUnknown, Amount: "1000", Precision: 2, Currency: "YER", SourceBalanceID: "source-1", DestinationBalanceID: "destination-1"}}}
	ledger := &reconciliationLedger{txns: map[string]*blnkgo.Transaction{"wallet_ref": {ParentTransaction: blnkgo.ParentTransaction{Reference: "wallet_ref", Status: "QUEUED", PreciseAmount: big.NewInt(1000), Precision: 2, Currency: "YER", Source: "source-1", Destination: "destination-1"}}}}
	svc := NewReconciliationService(store, ledger)
	result, err := svc.Reconcile(context.Background(), "tr1")
	if err != nil || result.Status != StatusUnknown || len(store.updates) != 0 {
		t.Fatalf("queued ledger state must remain unknown: %+v %v %+v", result, err, store.updates)
	}
}
func TestReconcileTransferDoesNotPersistWhenLedgerLookupFails(t *testing.T) {
	store := &reconciliationStore{items: []Transfer{{ID: "tr1", Reference: "wallet_ref", Status: StatusUnknown, Amount: "1000", Precision: 2, Currency: "YER", SourceBalanceID: "source-1", DestinationBalanceID: "destination-1"}}}
	ledger := &reconciliationLedger{err: errors.New("unavailable")}
	_, err := NewReconciliationService(store, ledger).Reconcile(context.Background(), "tr1")
	if err == nil || len(store.updates) != 0 {
		t.Fatalf("lookup error must not change state: %v %+v", err, store.updates)
	}
}

func TestReconciliationHandlerSupportsPurchaseRoutePrefix(t *testing.T) {
	h := NewReconciliationHandlerAtPath(nil, NewReconciliationService(&reconciliationStore{}, &reconciliationLedger{}), nil, "/v1/admin/purchases/reconciliation")
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/purchases/reconciliation", nil)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("custom reconciliation path not routed: got %d", res.Code)
	}
}

func TestReconcileTransferRejectsLedgerRecordWithMismatchedFinancialDetails(t *testing.T) {
	base := Transfer{ID: "tr1", Reference: "wallet_ref", Status: StatusUnknown, Amount: "1000", Precision: 2, Currency: "YER", SourceBalanceID: "source-1", DestinationBalanceID: "destination-1"}
	tests := []struct {
		name   string
		mutate func(*blnkgo.Transaction)
	}{
		{name: "reference", mutate: func(txn *blnkgo.Transaction) { txn.Reference = "wallet_other_commit" }},
		{name: "amount", mutate: func(txn *blnkgo.Transaction) { txn.PreciseAmount = big.NewInt(1001) }},
		{name: "precision", mutate: func(txn *blnkgo.Transaction) { txn.Precision = 3 }},
		{name: "currency", mutate: func(txn *blnkgo.Transaction) { txn.Currency = "USD" }},
		{name: "source", mutate: func(txn *blnkgo.Transaction) { txn.Source = "other-source" }},
		{name: "destination", mutate: func(txn *blnkgo.Transaction) { txn.Destination = "other-destination" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			store := &reconciliationStore{items: []Transfer{base}}
			txn := &blnkgo.Transaction{ParentTransaction: blnkgo.ParentTransaction{Reference: "wallet_ref_commit", Status: "APPLIED", PreciseAmount: big.NewInt(1000), Precision: 2, Currency: "YER", Source: "source-1", Destination: "destination-1"}, TransactionID: "txn-1"}
			tc.mutate(txn)
			ledger := &reconciliationLedger{txns: map[string]*blnkgo.Transaction{"wallet_ref_commit": txn}}
			if _, err := NewReconciliationService(store, ledger).Reconcile(context.Background(), base.ID); err == nil {
				t.Fatal("mismatched ledger transaction must be rejected")
			}
			if len(store.updates) != 0 {
				t.Fatalf("mismatched ledger transaction must not be persisted: %+v", store.updates)
			}
		})
	}
}
