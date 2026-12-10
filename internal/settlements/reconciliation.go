package settlements

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
	"time"

	blnkgo "github.com/blnkfinance/blnk-go"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/ledger"
)

var ErrReconciliationUnavailable = errors.New("merchant settlement reconciliation unavailable")
var ErrReconciliationNotFound = errors.New("merchant settlement reconciliation run not found")

type ReconciliationLedger interface {
	GetTransactionByReference(string) (*blnkgo.Transaction, error)
}

type ReconciliationSource struct {
	Item                 Item
	SourceBalanceID      string
	DestinationBalanceID string
	FeeBalanceID         string
	SourceStatus         string
	StoredReference      string
}

type ReconciliationRun struct {
	ID             string    `json:"id"`
	BatchID        string    `json:"batch_id"`
	Status         string    `json:"status"`
	TotalItems     int       `json:"total_items"`
	MatchedItems   int       `json:"matched_items"`
	ExceptionItems int       `json:"exception_items"`
	UnknownItems   int       `json:"unknown_items"`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
}

type ReconciliationItem struct {
	ID                  string    `json:"id,omitempty"`
	RunID               string    `json:"run_id,omitempty"`
	SettlementItemID    string    `json:"settlement_item_id"`
	SourceType          string    `json:"source_type"`
	SourceID            string    `json:"source_id"`
	SourceReference     string    `json:"source_reference"`
	Status              string    `json:"status"`
	ReasonCode          string    `json:"reason_code,omitempty"`
	LedgerTransactionID string    `json:"ledger_transaction_id,omitempty"`
	CheckedAt           time.Time `json:"checked_at"`
}

type ReconciliationRepository interface {
	LoadReconciliationSources(context.Context, string) (Batch, []ReconciliationSource, error)
	SaveReconciliationRun(context.Context, ReconciliationRun, []ReconciliationItem) (ReconciliationRun, error)
	ListReconciliationRuns(context.Context, string, int) ([]ReconciliationRun, error)
	GetReconciliationRun(context.Context, string, string) (ReconciliationRun, []ReconciliationItem, error)
}

func (s *Service) ReconcileBatch(ctx context.Context, batchID, actorID string) (ReconciliationRun, error) {
	if s == nil || s.store == nil || s.ledger == nil || strings.TrimSpace(batchID) == "" || batchID != strings.TrimSpace(batchID) ||
		strings.TrimSpace(actorID) == "" || actorID != strings.TrimSpace(actorID) {
		return ReconciliationRun{}, ErrReconciliationUnavailable
	}
	repository, ok := s.store.(ReconciliationRepository)
	if !ok {
		return ReconciliationRun{}, ErrReconciliationUnavailable
	}
	batch, sources, err := repository.LoadReconciliationSources(ctx, batchID)
	if err != nil {
		return ReconciliationRun{}, err
	}
	if batch.ID != batchID || batch.Status != "approved" {
		return ReconciliationRun{}, ErrInvalidState
	}
	if len(sources) == 0 {
		return ReconciliationRun{}, ErrNoSettlementItems
	}

	checkedAt := s.clock.Now().UTC()
	results := make([]ReconciliationItem, 0, len(sources))
	run := ReconciliationRun{BatchID: batchID, CreatedBy: actorID, CreatedAt: checkedAt, TotalItems: len(sources)}
	for _, source := range sources {
		result := reconcileSettlementSource(s.ledger, batch, source, checkedAt)
		results = append(results, result)
		switch result.Status {
		case "matched":
			run.MatchedItems++
		case "unknown":
			run.UnknownItems++
		default:
			run.ExceptionItems++
		}
	}
	switch {
	case run.ExceptionItems > 0:
		run.Status = "exception"
	case run.UnknownItems > 0:
		run.Status = "unknown"
	default:
		run.Status = "matched"
	}
	id, err := newReconciliationID()
	if err != nil {
		return ReconciliationRun{}, err
	}
	run.ID = id
	return repository.SaveReconciliationRun(ctx, run, results)
}

func (s *Service) ListReconciliationRuns(ctx context.Context, batchID string, limit int) ([]ReconciliationRun, error) {
	if s == nil || s.store == nil || strings.TrimSpace(batchID) == "" || batchID != strings.TrimSpace(batchID) || limit < 1 || limit > 100 {
		return nil, ErrInvalidRequest
	}
	repository, ok := s.store.(ReconciliationRepository)
	if !ok {
		return nil, ErrReconciliationUnavailable
	}
	return repository.ListReconciliationRuns(ctx, batchID, limit)
}

func (s *Service) GetReconciliationRun(ctx context.Context, batchID, runID string) (ReconciliationRun, []ReconciliationItem, error) {
	if s == nil || s.store == nil || strings.TrimSpace(batchID) == "" || batchID != strings.TrimSpace(batchID) ||
		strings.TrimSpace(runID) == "" || runID != strings.TrimSpace(runID) {
		return ReconciliationRun{}, nil, ErrInvalidRequest
	}
	repository, ok := s.store.(ReconciliationRepository)
	if !ok {
		return ReconciliationRun{}, nil, ErrReconciliationUnavailable
	}
	return repository.GetReconciliationRun(ctx, batchID, runID)
}

func reconcileSettlementSource(ledgerClient ReconciliationLedger, batch Batch, source ReconciliationSource, checkedAt time.Time) ReconciliationItem {
	item := source.Item
	result := ReconciliationItem{
		SettlementItemID: item.ID, SourceType: item.SourceType, SourceID: item.SourceID,
		SourceReference: item.SourceReference, CheckedAt: checkedAt,
	}
	if item.BatchID != batch.ID || item.AllocationStatus != "allocated" || item.Currency != batch.Currency || item.AmountPrecision != batch.AmountPrecision {
		result.Status, result.ReasonCode = "mismatch", "batch_source_mismatch"
		return result
	}
	if source.SourceStatus != "applied" || source.StoredReference != item.SourceReference {
		result.Status, result.ReasonCode = "mismatch", "source_posting_mismatch"
		return result
	}
	commit, commitErr := ledgerClient.GetTransactionByReference(item.SourceReference + "_commit")
	transaction := commit
	if commitErr != nil || transaction == nil {
		parent, parentErr := ledgerClient.GetTransactionByReference(item.SourceReference)
		if parentErr == nil && parent != nil {
			transaction = parent
		} else if (commitErr == nil || errors.Is(commitErr, ledger.ErrTransactionNotFound)) &&
			(parentErr == nil || errors.Is(parentErr, ledger.ErrTransactionNotFound)) {
			result.Status, result.ReasonCode = "missing", "ledger_transaction_missing"
			return result
		} else {
			result.Status, result.ReasonCode = "unknown", "ledger_lookup_failed"
			return result
		}
	}
	result.LedgerTransactionID = transaction.TransactionID
	status := strings.ToUpper(string(transaction.Status))
	if status != "APPLIED" {
		switch status {
		case "INFLIGHT", "QUEUED", "PENDING", "UNKNOWN", "PROCESSING":
			result.Status, result.ReasonCode = "unknown", "ledger_transaction_not_final"
		default:
			result.Status, result.ReasonCode = "mismatch", "ledger_status_mismatch"
		}
		return result
	}
	if reason := validateSettlementLedgerTransaction(source, transaction); reason != "" {
		result.Status, result.ReasonCode = "mismatch", reason
		return result
	}
	result.Status = "matched"
	return result
}

func validateSettlementLedgerTransaction(source ReconciliationSource, transaction *blnkgo.Transaction) string {
	item := source.Item
	if transaction == nil || (transaction.Reference != item.SourceReference && transaction.Reference != item.SourceReference+"_commit") || strings.TrimSpace(transaction.TransactionID) == "" {
		return "ledger_reference_mismatch"
	}
	amount := transaction.PreciseAmount
	if amount == nil && strings.TrimSpace(transaction.AmountString) != "" {
		amount, _ = new(big.Int).SetString(strings.TrimSpace(transaction.AmountString), 10)
	}
	expectedGross, grossOK := new(big.Int).SetString(item.GrossAmount, 10)
	fee, feeOK := new(big.Int).SetString(item.FeeAmount, 10)
	net, netOK := new(big.Int).SetString(item.MerchantNetAmount, 10)
	if !grossOK || !feeOK || !netOK || amount == nil || expectedGross.Sign() <= 0 || fee.Sign() < 0 || net.Sign() <= 0 ||
		amount.Cmp(expectedGross) != 0 || new(big.Int).Add(new(big.Int).Set(fee), net).Cmp(expectedGross) != 0 {
		return "ledger_amount_mismatch"
	}
	if transaction.Precision != item.AmountPrecision {
		return "ledger_precision_mismatch"
	}
	if transaction.Currency != item.Currency {
		return "ledger_currency_mismatch"
	}
	if source.SourceBalanceID == "" || source.DestinationBalanceID == "" || source.SourceBalanceID == source.DestinationBalanceID {
		return "source_balance_mapping_invalid"
	}
	if item.SourceType != "purchase" && item.SourceType != "refund" {
		return "source_type_invalid"
	}
	if fee.Sign() == 0 {
		if transaction.Source != source.SourceBalanceID || transaction.Destination != source.DestinationBalanceID || len(transaction.Sources) != 0 || len(transaction.Destinations) != 0 {
			return "ledger_balance_legs_mismatch"
		}
		return ""
	}
	if source.FeeBalanceID == "" || source.FeeBalanceID == source.SourceBalanceID || source.FeeBalanceID == source.DestinationBalanceID {
		return "source_fee_mapping_invalid"
	}
	expected := map[string]string{source.FeeBalanceID: fee.String()}
	if item.SourceType == "purchase" {
		if transaction.Source != source.SourceBalanceID || transaction.Destination != "" || len(transaction.Sources) != 0 {
			return "ledger_balance_legs_mismatch"
		}
		expected[source.DestinationBalanceID] = net.String()
		if !settlementDistributionMatches(transaction.Destinations, expected) {
			return "ledger_fee_distribution_mismatch"
		}
		return ""
	}
	if item.SourceType == "refund" {
		if transaction.Source != "" || transaction.Destination != source.DestinationBalanceID || len(transaction.Destinations) != 0 {
			return "ledger_balance_legs_mismatch"
		}
		expected[source.SourceBalanceID] = net.String()
		if !settlementDistributionMatches(transaction.Sources, expected) {
			return "ledger_fee_distribution_mismatch"
		}
		return ""
	}
	return "source_type_invalid"
}

func settlementDistributionMatches(actual []blnkgo.Source, expected map[string]string) bool {
	if len(actual) != len(expected) {
		return false
	}
	seen := make(map[string]struct{}, len(actual))
	for _, leg := range actual {
		if _, duplicate := seen[leg.Identifier]; duplicate || leg.Identifier == "" {
			return false
		}
		seen[leg.Identifier] = struct{}{}
		actualAmount, ok := new(big.Int).SetString(strings.TrimSpace(leg.PreciseDistribution), 10)
		if !ok {
			return false
		}
		expectedAmount, ok := new(big.Int).SetString(expected[leg.Identifier], 10)
		if !ok || actualAmount.Cmp(expectedAmount) != 0 {
			return false
		}
	}
	return len(seen) == len(expected)
}

func newReconciliationID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "str_" + hex.EncodeToString(raw[:]), nil
}
