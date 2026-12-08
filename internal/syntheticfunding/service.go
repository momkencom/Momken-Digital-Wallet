package syntheticfunding

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"

	blnkgo "github.com/blnkfinance/blnk-go"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/ledger"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/transfers"
)

var (
	ErrDisabled  = errors.New("synthetic funding is disabled")
	ErrInvalid   = errors.New("invalid synthetic funding request")
	ErrForbidden = errors.New("synthetic funding is restricted to administrators")
	ErrConflict  = errors.New("idempotency key was used with a different request")
	ErrUnknown   = errors.New("synthetic funding outcome is unknown; retry with the same idempotency key")
)

const (
	StatusInitiating = "initiating"
	StatusPending    = "pending"
	StatusApplied    = "applied"
	StatusRejected   = "rejected"
	StatusUnknown    = "unknown"
)

type Policy = transfers.Policy
type PolicyProvider interface {
	ActivePolicy(context.Context, string) (transfers.Policy, error)
}
type Ledger interface {
	CreateTransaction(ledger.TransactionRequest) (*blnkgo.Transaction, error)
	GetTransactionByReference(string) (*blnkgo.Transaction, error)
	GetBalance(string, bool) (*blnkgo.LedgerBalance, error)
}
type Store interface {
	Reserve(context.Context, Funding) (Funding, bool, error)
	Update(context.Context, string, string, string) error
	LockFunding(context.Context, string) (func(), error)
}
type Wallet struct{ BalanceID, Currency, LedgerID, Status string }
type WalletResolver interface {
	ResolveActiveWallet(context.Context, string) (Wallet, error)
}
type Settings struct {
	Enabled        bool
	LedgerID       string
	SourceBalances map[string]string
}
type Request struct {
	ActorID, IdempotencyKey, WalletID, Currency string
	Amount                                      *big.Int
}
type Funding struct {
	ID, ActorID, IdempotencyKey, Fingerprint, Reference, WalletID, SourceBalanceID, DestinationBalanceID, Amount, Currency, Status, BlnkTransactionID string
	Precision, PolicyVersion                                                                                                                          int64
}
type Service struct {
	store    Store
	ledger   Ledger
	wallets  WalletResolver
	policies PolicyProvider
	settings Settings
}

func NewService(store Store, ledgerClient Ledger, wallets WalletResolver, policies PolicyProvider, settings Settings) *Service {
	return &Service{store: store, ledger: ledgerClient, wallets: wallets, policies: policies, settings: settings}
}

func (s *Service) Fund(ctx context.Context, req Request) (Funding, error) {
	if s == nil || !s.settings.Enabled {
		return Funding{}, ErrDisabled
	}
	if s.store == nil || s.ledger == nil || s.wallets == nil || s.policies == nil || strings.TrimSpace(req.ActorID) == "" || strings.TrimSpace(req.IdempotencyKey) == "" || req.IdempotencyKey != strings.TrimSpace(req.IdempotencyKey) || len(req.IdempotencyKey) > 128 || strings.TrimSpace(req.WalletID) == "" || req.WalletID != strings.TrimSpace(req.WalletID) || req.Amount == nil || req.Amount.Sign() <= 0 || len(req.Amount.String()) > 78 || (req.Currency != "YER" && req.Currency != "SAR" && req.Currency != "USD") {
		return Funding{}, ErrInvalid
	}
	policy, err := s.policies.ActivePolicy(ctx, req.Currency)
	if err != nil || policy.Version <= 0 || policy.Precision <= 0 || policy.Currency != req.Currency || policy.RoundingMode != "reject" || policy.MinAmount == nil || policy.MaxAmount == nil || policy.MinAmount.Sign() <= 0 || policy.MaxAmount.Cmp(policy.MinAmount) < 0 || req.Amount.Cmp(policy.MinAmount) < 0 || req.Amount.Cmp(policy.MaxAmount) > 0 {
		return Funding{}, ErrInvalid
	}
	sourceID := s.settings.SourceBalances[req.Currency]
	if strings.TrimSpace(sourceID) == "" {
		return Funding{}, ErrDisabled
	}
	destination, err := s.wallets.ResolveActiveWallet(ctx, req.WalletID)
	if err != nil || destination.Status != "active" || destination.Currency != req.Currency || destination.LedgerID != s.settings.LedgerID || strings.TrimSpace(destination.BalanceID) == "" || destination.BalanceID == sourceID {
		return Funding{}, ErrInvalid
	}
	destinationBalance, err := s.ledger.GetBalance(destination.BalanceID, true)
	if err != nil || destinationBalance == nil || destinationBalance.BalanceID != destination.BalanceID || destinationBalance.LedgerID != s.settings.LedgerID || destinationBalance.Currency != req.Currency {
		return Funding{}, ErrInvalid
	}
	fingerprint := fingerprint(req)
	id, err := randomID()
	if err != nil {
		return Funding{}, err
	}
	ref, err := randomID()
	if err != nil {
		return Funding{}, err
	}
	candidate := Funding{ID: id, ActorID: req.ActorID, IdempotencyKey: req.IdempotencyKey, Fingerprint: fingerprint, Reference: "synthetic_" + ref, WalletID: req.WalletID, SourceBalanceID: sourceID, DestinationBalanceID: destination.BalanceID, Amount: req.Amount.String(), Currency: req.Currency, Precision: policy.Precision, PolicyVersion: policy.Version, Status: StatusInitiating}
	reserved, created, err := s.store.Reserve(ctx, candidate)
	if err != nil {
		return Funding{}, fmt.Errorf("reserve synthetic funding: %w", err)
	}
	unlock, err := s.store.LockFunding(ctx, reserved.ID)
	if err != nil {
		return Funding{}, fmt.Errorf("lock synthetic funding: %w", err)
	}
	defer unlock()
	reserved, _, err = s.store.Reserve(ctx, candidate)
	if err != nil {
		return Funding{}, fmt.Errorf("reload synthetic funding: %w", err)
	}
	created = created && reserved.Status == StatusInitiating
	if reserved.Fingerprint != fingerprint {
		return Funding{}, ErrConflict
	}
	if !created {
		switch reserved.Status {
		case StatusPending, StatusApplied, StatusRejected:
			return reserved, nil
		case StatusInitiating, StatusUnknown:
			txn, lookupErr := s.ledger.GetTransactionByReference(reserved.Reference)
			if lookupErr == nil && txn != nil {
				return s.persist(ctx, reserved, txn)
			}
			// Never issue a second debit when the first ledger write may have
			// succeeded but its outcome cannot currently be confirmed.
			return reserved, fmt.Errorf("%w: %v", ErrUnknown, lookupErr)
		default:
			return reserved, nil
		}
	}
	// Check the prefunded source only for a new operation. Replays must return
	// the durable result even when the original debit has since drained it.
	source, err := s.ledger.GetBalance(sourceID, true)
	if err != nil || source == nil || source.BalanceID != sourceID || source.LedgerID != s.settings.LedgerID || source.Currency != req.Currency || !strings.HasPrefix(source.Indicator, "@") || source.MetaData["synthetic_source"] != true || source.MetaData["environment"] != "development" || source.Balance == nil || source.Balance.Sign() <= 0 || source.Balance.Cmp(req.Amount) < 0 {
		if updateErr := s.store.Update(ctx, reserved.ID, StatusRejected, ""); updateErr != nil {
			return Funding{}, fmt.Errorf("reject synthetic funding without a valid prefunded source: %w", updateErr)
		}
		return Funding{}, ErrDisabled
	}
	txn, err := s.ledger.CreateTransaction(ledger.TransactionRequest{PreciseAmount: new(big.Int).Set(req.Amount), Precision: reserved.Precision, Currency: reserved.Currency, Reference: reserved.Reference, Source: reserved.SourceBalanceID, Destination: reserved.DestinationBalanceID, Description: "Development synthetic wallet funding", MetaData: blnkgo.MetaData{"synthetic": true, "environment": "development", "initiated_by": req.ActorID, "policy_version": reserved.PolicyVersion}})
	if err != nil {
		txn, err = s.ledger.GetTransactionByReference(reserved.Reference)
		if err != nil || txn == nil {
			_ = s.store.Update(ctx, reserved.ID, StatusUnknown, "")
			return Funding{}, fmt.Errorf("%w: %v", ErrUnknown, err)
		}
	}
	if txn == nil {
		_ = s.store.Update(ctx, reserved.ID, StatusUnknown, "")
		return Funding{}, ErrUnknown
	}
	return s.persist(ctx, reserved, txn)
}

func (s *Service) persist(ctx context.Context, f Funding, txn *blnkgo.Transaction) (Funding, error) {
	status := StatusUnknown
	switch strings.ToUpper(string(txn.Status)) {
	case "APPLIED":
		status = StatusApplied
	case "REJECTED", "VOID":
		status = StatusRejected
	case "QUEUED", "INFLIGHT":
		status = StatusPending
	}
	if err := s.store.Update(ctx, f.ID, status, txn.TransactionID); err != nil {
		return Funding{}, fmt.Errorf("persist synthetic funding result: %w", err)
	}
	f.Status = status
	f.BlnkTransactionID = txn.TransactionID
	return f, nil
}
func fingerprint(r Request) string {
	raw := strings.Join([]string{r.ActorID, r.WalletID, r.Amount.String(), r.Currency}, "\x00")
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
func randomID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
