package reconciliation

import (
	"context"
	"math/big"
	"sort"
	"strings"

	blnkgo "github.com/blnkfinance/blnk-go"
)

func effectiveLedgerTransactions(transactions []blnkgo.Transaction) []blnkgo.Transaction {
	commits := make(map[string][]blnkgo.Transaction)
	for _, txn := range transactions {
		if strings.HasSuffix(txn.Reference, "_commit") {
			baseReference := strings.TrimSuffix(txn.Reference, "_commit")
			if baseReference != "" {
				txn.Reference = baseReference
				commits[baseReference] = append(commits[baseReference], txn)
			}
		}
	}
	items := make([]blnkgo.Transaction, 0, len(transactions))
	seen := make(map[string]struct{}, len(transactions))
	for _, txn := range transactions {
		if strings.HasSuffix(txn.Reference, "_commit") {
			continue
		}
		if committed, ok := commits[txn.Reference]; ok {
			items = append(items, committed...)
		} else {
			items = append(items, txn)
		}
		seen[txn.Reference] = struct{}{}
	}
	for reference, committed := range commits {
		if _, exists := seen[reference]; !exists {
			items = append(items, committed...)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].CreatedAt.After(items[j].CreatedAt)
		}
		return items[i].Reference > items[j].Reference
	})
	return items
}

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
	transactions = effectiveLedgerTransactions(transactions)
	items := make([]LedgerRecord, 0, len(transactions))
	for _, txn := range transactions {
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
