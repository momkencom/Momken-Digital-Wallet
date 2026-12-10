package reconciliation

import (
	"math/big"
	"testing"

	blnkgo "github.com/blnkfinance/blnk-go"
)

type transactionListFake struct {
	rows     []blnkgo.Transaction
	complete bool
}

func (f transactionListFake) ListTransactions(int, int) ([]blnkgo.Transaction, bool, error) {
	return f.rows, f.complete, nil
}

func TestBlnkSourceIncludesEveryLedgerPostingClass(t *testing.T) {
	rows := []blnkgo.Transaction{
		{ParentTransaction: blnkgo.ParentTransaction{Reference: "wallet_transfer", PreciseAmount: big.NewInt(123), Precision: 2, Currency: "YER", Source: "src", Destination: "dst", Status: "INFLIGHT"}},
		{ParentTransaction: blnkgo.ParentTransaction{Reference: "wallet_transfer_commit", PreciseAmount: big.NewInt(123), Precision: 2, Currency: "YER", Source: "src", Destination: "dst", Status: blnkgo.PryTransactionStatusApplied}},
		{ParentTransaction: blnkgo.ParentTransaction{Reference: "synthetic_funding", PreciseAmount: big.NewInt(456), Precision: 2, Currency: "SAR", Source: "test", Destination: "wallet", Status: blnkgo.PryTransactionStatusApplied}},
		{ParentTransaction: blnkgo.ParentTransaction{Reference: "other_payment", PreciseAmount: big.NewInt(789), Precision: 2, Currency: "USD", Status: blnkgo.PryTransactionStatusApplied}},
	}
	got, complete, err := NewBlnkSource(transactionListFake{rows: rows, complete: true}).ListLedgerRecords(t.Context(), 100, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !complete || len(got) != 3 {
		t.Fatalf("expected every Blnk transaction, got %#v", got)
	}
	if got[0].Reference != "wallet_transfer" || got[0].Status != string(blnkgo.PryTransactionStatusApplied) {
		t.Fatalf("committed child must replace its inflight parent under the original reference: %#v", got[0])
	}
	if got[0].Amount != "123" || got[1].Amount != "456" || got[2].Amount != "789" {
		t.Fatalf("precise amounts not preserved: %#v", got)
	}
	if got[2].Reference != "other_payment" || got[2].Currency != "USD" {
		t.Fatalf("non-wallet posting was filtered or corrupted: %#v", got[2])
	}
}

func TestBlnkSourcePreservesDuplicateCommittedReferencesForMatching(t *testing.T) {
	rows := []blnkgo.Transaction{
		{ParentTransaction: blnkgo.ParentTransaction{Reference: "wallet_duplicate", PreciseAmount: big.NewInt(100), Precision: 2, Currency: "YER", Source: "src", Destination: "dst", Status: "INFLIGHT"}},
		{ParentTransaction: blnkgo.ParentTransaction{Reference: "wallet_duplicate_commit", PreciseAmount: big.NewInt(100), Precision: 2, Currency: "YER", Source: "src", Destination: "dst", Status: blnkgo.PryTransactionStatusApplied}},
		{ParentTransaction: blnkgo.ParentTransaction{Reference: "wallet_duplicate_commit", PreciseAmount: big.NewInt(200), Precision: 2, Currency: "YER", Source: "src", Destination: "dst", Status: blnkgo.PryTransactionStatusApplied}},
	}
	got, _, err := NewBlnkSource(transactionListFake{rows: rows, complete: true}).ListLedgerRecords(t.Context(), 100, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Reference != "wallet_duplicate" || got[1].Reference != "wallet_duplicate" {
		t.Fatalf("duplicate committed references must remain visible to reconciliation: %#v", got)
	}
}

func TestBlnkSourcePreservesExactMultiDestinationDistributions(t *testing.T) {
	rows := []blnkgo.Transaction{{
		ParentTransaction: blnkgo.ParentTransaction{
			Reference: "purchase-fee", PreciseAmount: big.NewInt(10000), Precision: 2,
			Currency: "YER", Source: "bln-customer", Status: blnkgo.PryTransactionStatusApplied,
			Destinations: []blnkgo.Source{
				{Identifier: "bln-merchant", PreciseDistribution: "9733"},
				{Identifier: "bln-fees", PreciseDistribution: "267"},
			},
		},
	}}
	got, complete, err := NewBlnkSource(transactionListFake{rows: rows, complete: true}).ListLedgerRecords(t.Context(), 100, 2)
	if err != nil || !complete || len(got) != 1 {
		t.Fatalf("expected one complete multi-destination ledger record: %#v complete=%t err=%v", got, complete, err)
	}
	if len(got[0].Destinations) != 2 ||
		got[0].Destinations[0] != (DestinationLeg{BalanceID: "bln-merchant", PreciseAmount: "9733"}) ||
		got[0].Destinations[1] != (DestinationLeg{BalanceID: "bln-fees", PreciseAmount: "267"}) {
		t.Fatalf("exact destination distributions were not preserved: %#v", got[0].Destinations)
	}
}

func TestBlnkSourcePreservesExactMultiSourceDistributions(t *testing.T) {
	rows := []blnkgo.Transaction{{
		ParentTransaction: blnkgo.ParentTransaction{
			Reference: "purchase-refund-fee", PreciseAmount: big.NewInt(6000), Precision: 2,
			Currency: "YER", Destination: "bln-customer", Status: blnkgo.PryTransactionStatusApplied,
			Sources: []blnkgo.Source{
				{Identifier: "bln-merchant", PreciseDistribution: "5840"},
				{Identifier: "bln-fees", PreciseDistribution: "160"},
			},
		},
	}}
	got, _, err := NewBlnkSource(transactionListFake{rows: rows, complete: true}).ListLedgerRecords(t.Context(), 100, 2)
	if err != nil || len(got) != 1 {
		t.Fatalf("expected one ledger record: %#v err=%v", got, err)
	}
	if len(got[0].Sources) != 2 ||
		got[0].Sources[0] != (DestinationLeg{BalanceID: "bln-merchant", PreciseAmount: "5840"}) ||
		got[0].Sources[1] != (DestinationLeg{BalanceID: "bln-fees", PreciseAmount: "160"}) {
		t.Fatalf("exact source distributions were not preserved: %#v", got[0].Sources)
	}
}

func TestBlnkSourceAggregatesAppliedSplitLegsUnderParentReference(t *testing.T) {
	rows := []blnkgo.Transaction{
		{ParentTransaction: blnkgo.ParentTransaction{Reference: "wallet_purchase_1", PreciseAmount: big.NewInt(9733), Precision: 2, Currency: "YER", Source: "bln-customer", Destination: "bln-merchant", Status: blnkgo.PryTransactionStatusApplied}, ParentTransactionID: "txn-purchase-root"},
		{ParentTransaction: blnkgo.ParentTransaction{Reference: "wallet_purchase_2", PreciseAmount: big.NewInt(267), Precision: 2, Currency: "YER", Source: "bln-customer", Destination: "bln-fees", Status: blnkgo.PryTransactionStatusApplied}, ParentTransactionID: "txn-purchase-root"},
	}
	got, complete, err := NewBlnkSource(transactionListFake{rows: rows, complete: true}).ListLedgerRecords(t.Context(), 100, 2)
	if err != nil || !complete || len(got) != 1 {
		t.Fatalf("split ledger legs must normalize into one operation: %#v complete=%t err=%v", got, complete, err)
	}
	if got[0].Reference != "wallet_purchase" || got[0].Amount != "10000" ||
		got[0].Source != "bln-customer" || got[0].Destination != "" || len(got[0].Destinations) != 2 {
		t.Fatalf("split transaction parent reference or amount was not reconstructed: %#v", got[0])
	}
}
