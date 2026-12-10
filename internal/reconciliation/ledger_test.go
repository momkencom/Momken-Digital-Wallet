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
