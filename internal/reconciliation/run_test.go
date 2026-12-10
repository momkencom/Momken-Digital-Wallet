package reconciliation

import (
	"context"
	"errors"
	"testing"
)

type runStoreFake struct {
	saved   SavedRun
	list    []SavedRun
	saveErr error
}

func (f *runStoreFake) SaveRun(_ context.Context, run SavedRun) (SavedRun, error) {
	if f.saveErr != nil {
		return SavedRun{}, f.saveErr
	}
	f.saved = run
	return run, nil
}
func (f *runStoreFake) ListRuns(context.Context, int) ([]SavedRun, error) { return f.list, nil }

func TestRunServicePersistsPreviewWithActorAndFindings(t *testing.T) {
	app := fakeSource{records: []Record{{Reference: "wallet_a", Amount: "1", Precision: 2, Currency: "YER", Source: "s", Destination: "d", Status: "applied"}}}
	ledger := fakeLedger{records: nil, complete: false}
	store := &runStoreFake{}
	svc := NewRunService(NewPreviewService(app, ledger), store)
	got, err := svc.Create(context.Background(), "admin-1")
	if err != nil {
		t.Fatal(err)
	}
	if got.CreatedBy != "admin-1" || got.Scope != "wallet_transfers_synthetic_funding_merchant_purchases_fee_allocations_and_refunds_vs_blnk_extract" {
		t.Fatalf("run metadata missing: %#v", got)
	}
	if got.Complete {
		t.Fatal("partial scope must never be marked complete")
	}
	if store.saved.CreatedBy != "admin-1" {
		t.Fatalf("run not persisted: %#v", store.saved)
	}
}

func TestRunServiceDoesNotPersistWhenPreviewUnavailable(t *testing.T) {
	store := &runStoreFake{}
	svc := NewRunService(NewPreviewService(nil, nil), store)
	if _, err := svc.Create(context.Background(), "admin-1"); !errors.Is(err, ErrPreviewUnavailable) {
		t.Fatalf("expected preview error, got %v", err)
	}
	if store.saved.ID != "" {
		t.Fatal("failed preview was persisted")
	}
}
