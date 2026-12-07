package transfers

import (
	"context"
	"errors"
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
	store := &reconciliationStore{items: []Transfer{{ID: "tr1", Reference: "wallet_ref", Status: StatusUnknown}}}
	ledger := &reconciliationLedger{txns: map[string]*blnkgo.Transaction{"wallet_ref_commit": {ParentTransaction: blnkgo.ParentTransaction{Reference: "wallet_ref_commit", Status: "APPLIED"}, TransactionID: "txn-1"}}}
	svc := NewReconciliationService(store, ledger)
	result, err := svc.Reconcile(context.Background(), "tr1")
	if err != nil || result.Status != StatusApplied || len(store.updates) != 1 || store.updates[0].BlnkTransactionID != "txn-1" {
		t.Fatalf("expected commit transaction to reconcile applied: %+v %v %+v", result, err, store.updates)
	}
}
func TestReconcileTransferLeavesAmbiguousLedgerStateUnknown(t *testing.T) {
	store := &reconciliationStore{items: []Transfer{{ID: "tr1", Reference: "wallet_ref", Status: StatusUnknown}}}
	ledger := &reconciliationLedger{txns: map[string]*blnkgo.Transaction{"wallet_ref": {ParentTransaction: blnkgo.ParentTransaction{Reference: "wallet_ref", Status: "QUEUED"}}}}
	svc := NewReconciliationService(store, ledger)
	result, err := svc.Reconcile(context.Background(), "tr1")
	if err != nil || result.Status != StatusUnknown || len(store.updates) != 0 {
		t.Fatalf("queued ledger state must remain unknown: %+v %v %+v", result, err, store.updates)
	}
}
func TestReconcileTransferDoesNotPersistWhenLedgerLookupFails(t *testing.T) {
	store := &reconciliationStore{items: []Transfer{{ID: "tr1", Reference: "wallet_ref", Status: StatusUnknown}}}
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
