package reconciliation

import (
	"context"
	"math/big"
	"strings"

	blnkgo "github.com/blnkfinance/blnk-go"
)

type TransactionLister interface {
	ListTransactions(int, int) ([]blnkgo.Transaction, bool, error)
}
type BlnkSource struct{ client TransactionLister }

func NewBlnkSource(client TransactionLister) *BlnkSource { return &BlnkSource{client: client} }
func (s *BlnkSource) ListLedgerRecords(_ context.Context, pageSize, maxPages int) ([]LedgerRecord, bool, error) {
	if s == nil || s.client == nil {
		return nil, false, ErrPreviewUnavailable
	}
	transactions, complete, err := s.client.ListTransactions(pageSize, maxPages)
	if err != nil {
		return nil, false, err
	}
	items := make([]LedgerRecord, 0, len(transactions))
	for _, txn := range transactions {
		if !strings.HasPrefix(txn.Reference, "wallet_") && !strings.HasPrefix(txn.Reference, "synthetic_") {
			continue
		}
		amount := ""
		if txn.PreciseAmount != nil {
			amount = txn.PreciseAmount.String()
		} else if n, ok := new(big.Int).SetString(txn.AmountString, 10); ok {
			amount = n.String()
		}
		items = append(items, LedgerRecord{Reference: txn.Reference, Amount: amount, Precision: int(txn.Precision), Currency: txn.Currency, Source: txn.Source, Destination: txn.Destination, Status: string(txn.Status)})
	}
	return items, complete, nil
}
