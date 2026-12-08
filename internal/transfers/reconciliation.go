package transfers

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"

	blnkgo "github.com/blnkfinance/blnk-go"
)

var ErrReconciliationNotFound = errors.New("transfer not found for reconciliation")

type ReconciliationStore interface {
	ListReconciliation(context.Context, int) ([]Transfer, error)
	GetReconciliation(context.Context, string) (Transfer, bool, error)
	SaveReconciled(context.Context, Transfer) error
}
type ReconciliationLedger interface {
	GetTransactionByReference(string) (*blnkgo.Transaction, error)
}
type ReconciliationService struct {
	store  ReconciliationStore
	ledger ReconciliationLedger
}

func NewReconciliationService(store ReconciliationStore, ledger ReconciliationLedger) *ReconciliationService {
	return &ReconciliationService{store: store, ledger: ledger}
}
func (s *ReconciliationService) List(ctx context.Context, limit int) ([]Transfer, error) {
	if s == nil || s.store == nil || limit < 1 || limit > 100 {
		return nil, errors.New("invalid reconciliation request")
	}
	return s.store.ListReconciliation(ctx, limit)
}
func (s *ReconciliationService) Reconcile(ctx context.Context, id string) (Transfer, error) {
	if s == nil || s.store == nil || s.ledger == nil || strings.TrimSpace(id) == "" {
		return Transfer{}, errors.New("reconciliation service is not configured")
	}
	item, ok, err := s.store.GetReconciliation(ctx, id)
	if err != nil {
		return Transfer{}, err
	}
	if !ok {
		return Transfer{}, ErrReconciliationNotFound
	}
	if item.Status != StatusInitiating && item.Status != StatusPending && item.Status != StatusUnknown {
		return item, nil
	}
	// A committed child transaction is authoritative when present.
	txn, commitErr := s.ledger.GetTransactionByReference(item.Reference + "_commit")
	if commitErr != nil || txn == nil {
		// A missing commit child is normal for an uncommitted hold. The parent
		// lookup is still required; if both lookups fail, do not mutate state.
		parent, parentErr := s.ledger.GetTransactionByReference(item.Reference)
		if parentErr != nil {
			return Transfer{}, fmt.Errorf("lookup transfer and commit references: commit=%v parent=%w", commitErr, parentErr)
		}
		txn = parent
	}
	if txn == nil {
		return item, nil
	}
	status := mapLedgerStatus(fmt.Sprint(txn.Status))
	if status != StatusApplied && status != StatusRejected && status != StatusPending {
		return item, nil
	}
	if err := validateReconciliationTransaction(item, txn); err != nil {
		return Transfer{}, fmt.Errorf("ledger transaction does not match reserved transfer: %w", err)
	}
	item.Status = status
	item.BlnkTransactionID = txn.TransactionID
	if err := s.store.SaveReconciled(ctx, item); err != nil {
		return Transfer{}, fmt.Errorf("persist reconciled transfer: %w", err)
	}
	return item, nil
}

func validateReconciliationTransaction(item Transfer, txn *blnkgo.Transaction) error {
	if txn == nil {
		return errors.New("empty ledger transaction")
	}
	if txn.Reference != item.Reference && txn.Reference != item.Reference+"_commit" {
		return errors.New("reference mismatch")
	}
	if strings.TrimSpace(txn.TransactionID) == "" {
		return errors.New("transaction ID is missing")
	}
	amount := txn.PreciseAmount
	if amount == nil && strings.TrimSpace(txn.AmountString) != "" {
		amount, _ = new(big.Int).SetString(strings.TrimSpace(txn.AmountString), 10)
	}
	expectedAmount, ok := new(big.Int).SetString(strings.TrimSpace(item.Amount), 10)
	if !ok || amount == nil || amount.Cmp(expectedAmount) != 0 {
		return errors.New("precise amount mismatch")
	}
	if txn.Precision != item.Precision {
		return errors.New("precision mismatch")
	}
	if !strings.EqualFold(strings.TrimSpace(txn.Currency), strings.TrimSpace(item.Currency)) {
		return errors.New("currency mismatch")
	}
	if txn.Source != item.SourceBalanceID {
		return errors.New("source balance mismatch")
	}
	if txn.Destination != item.DestinationBalanceID {
		return errors.New("destination balance mismatch")
	}
	return nil
}
