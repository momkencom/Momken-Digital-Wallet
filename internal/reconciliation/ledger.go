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
	groups := make(map[string][]blnkgo.Transaction)
	standalone := make([]blnkgo.Transaction, 0, len(transactions))
	for _, txn := range transactions {
		_, splitLeg := splitLegReference(txn.Reference)
		if txn.ParentTransactionID != "" && splitLeg {
			groups[txn.ParentTransactionID] = append(groups[txn.ParentTransactionID], txn)
			continue
		}
		standalone = append(standalone, txn)
	}
	splitBases := make(map[string]struct{}, len(groups))
	for _, group := range groups {
		record, err := aggregateSplitTransactions(group)
		if err != nil {
			return nil, false, err
		}
		splitBases[record.Reference] = struct{}{}
		items = append(items, record)
	}
	for _, txn := range standalone {
		if _, isParentOfSplit := splitBases[txn.Reference]; isParentOfSplit {
			continue
		}
		items = append(items, ledgerRecordFromTransaction(txn))
	}
	sort.Slice(items, func(i, j int) bool {
		if !items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].CreatedAt.After(items[j].CreatedAt)
		}
		return items[i].Reference > items[j].Reference
	})
	return items, complete, nil
}

func splitLegReference(reference string) (string, bool) {
	index := strings.LastIndexByte(reference, '_')
	if index <= 0 || index == len(reference)-1 {
		return reference, false
	}
	suffix := reference[index+1:]
	for _, digit := range suffix {
		if digit < '0' || digit > '9' {
			return reference, false
		}
	}
	return reference[:index], true
}

func ledgerRecordFromTransaction(txn blnkgo.Transaction) LedgerRecord {
	amount := ""
	if txn.PreciseAmount != nil {
		amount = txn.PreciseAmount.String()
	} else if parsed, ok := new(big.Int).SetString(txn.AmountString, 10); ok {
		amount = parsed.String()
	}
	destinations := make([]DestinationLeg, 0, len(txn.Destinations))
	for _, leg := range txn.Destinations {
		precise := leg.PreciseDistribution
		if precise == "" {
			precise = string(leg.Distribution)
		}
		destinations = append(destinations, DestinationLeg{BalanceID: leg.Identifier, PreciseAmount: precise})
	}
	sources := make([]DestinationLeg, 0, len(txn.Sources))
	for _, leg := range txn.Sources {
		precise := leg.PreciseDistribution
		if precise == "" {
			precise = string(leg.Distribution)
		}
		sources = append(sources, DestinationLeg{BalanceID: leg.Identifier, PreciseAmount: precise})
	}
	return LedgerRecord{Reference: txn.Reference, Amount: amount, Precision: int(txn.Precision), Currency: txn.Currency, Source: txn.Source, Destination: txn.Destination, Destinations: destinations, Sources: sources, Status: string(txn.Status), CreatedAt: txn.CreatedAt}
}

func aggregateSplitTransactions(group []blnkgo.Transaction) (LedgerRecord, error) {
	if len(group) == 0 {
		return LedgerRecord{}, ErrPreviewUnavailable
	}
	first := group[0]
	baseReference, ok := splitLegReference(first.Reference)
	if !ok {
		return LedgerRecord{}, ErrPreviewUnavailable
	}
	total := new(big.Int)
	sources := make(map[string]*big.Int)
	destinations := make(map[string]*big.Int)
	for _, txn := range group {
		reference, valid := splitLegReference(txn.Reference)
		if !valid || reference != baseReference || txn.PreciseAmount == nil || txn.PreciseAmount.Sign() <= 0 ||
			txn.Precision != first.Precision || txn.Currency != first.Currency || txn.Status != first.Status {
			return LedgerRecord{}, ErrPreviewUnavailable
		}
		total.Add(total, txn.PreciseAmount)
		if txn.Source != "" {
			if sources[txn.Source] == nil {
				sources[txn.Source] = new(big.Int)
			}
			sources[txn.Source].Add(sources[txn.Source], txn.PreciseAmount)
		}
		if txn.Destination != "" {
			if destinations[txn.Destination] == nil {
				destinations[txn.Destination] = new(big.Int)
			}
			destinations[txn.Destination].Add(destinations[txn.Destination], txn.PreciseAmount)
		}
	}
	record := LedgerRecord{Reference: baseReference, Amount: total.String(), Precision: int(first.Precision), Currency: first.Currency, Status: string(first.Status), CreatedAt: first.CreatedAt}
	if len(sources) == 1 {
		for balanceID := range sources {
			record.Source = balanceID
		}
	} else {
		for balanceID, amount := range sources {
			record.Sources = append(record.Sources, DestinationLeg{BalanceID: balanceID, PreciseAmount: amount.String()})
		}
		sort.Slice(record.Sources, func(i, j int) bool { return record.Sources[i].BalanceID < record.Sources[j].BalanceID })
	}
	if len(destinations) == 1 {
		for balanceID := range destinations {
			record.Destination = balanceID
		}
	} else {
		for balanceID, amount := range destinations {
			record.Destinations = append(record.Destinations, DestinationLeg{BalanceID: balanceID, PreciseAmount: amount.String()})
		}
		sort.Slice(record.Destinations, func(i, j int) bool { return record.Destinations[i].BalanceID < record.Destinations[j].BalanceID })
	}
	return record, nil
}
