package statements

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/ledger"
)

var ErrWalletNotFound = errors.New("wallet not found")

type Entry struct {
	ID                              string    `json:"id"`
	Direction                       string    `json:"direction"`
	Amount                          string    `json:"precise_amount"`
	Precision                       int       `json:"precision"`
	Currency                        string    `json:"currency"`
	Description                     string    `json:"description"`
	CounterpartyName                string    `json:"counterparty_display_name,omitempty"`
	CounterpartyAccountNumberMasked string    `json:"counterparty_account_number_masked,omitempty"`
	Status                          string    `json:"status"`
	CreatedAt                       time.Time `json:"created_at"`
}
type Balance struct {
	Amount    string `json:"precise_amount"`
	Precision int    `json:"precision"`
	Currency  string `json:"currency"`
}
type Query struct {
	Limit, Offset int
	From, To      time.Time
}
type Statement struct {
	WalletID string  `json:"wallet_id"`
	Currency string  `json:"currency"`
	Balance  Balance `json:"balance"`
	Entries  []Entry `json:"entries"`
	Limit    int     `json:"limit"`
	Offset   int     `json:"offset"`
	Source   string  `json:"entries_source"`
}
type Store interface {
	ResolveWallet(context.Context, string, string) (string, string, error)
	ListEntries(context.Context, string, string, int, int, time.Time, time.Time) ([]Entry, error)
}
type WalletReference struct {
	ID        string
	Currency  string
	BalanceID string
}
type WalletListStore interface {
	ListWalletsForOwner(context.Context, string) ([]WalletReference, error)
}
type WalletBalance struct {
	WalletID string  `json:"wallet_id"`
	Currency string  `json:"currency"`
	Balance  Balance `json:"balance"`
}
type AdminStore interface {
	ResolveWalletForAdmin(context.Context, string) (string, string, error)
	ListAdminEntries(context.Context, string, int, int, time.Time, time.Time) ([]Entry, error)
}
type Ledger interface {
	GetBalance(string) (*Balance, error)
}
type Service struct {
	store  Store
	ledger Ledger
}

func NewService(store Store, ledger Ledger) *Service { return &Service{store: store, ledger: ledger} }
func validQuery(walletID string, q Query) bool {
	return strings.TrimSpace(walletID) != "" && q.Limit >= 1 && q.Limit <= 100 && q.Offset >= 0 && (q.From.IsZero() || q.To.IsZero() || !q.From.After(q.To))
}
func statementResult(ctx context.Context, ledger Ledger, walletID, balanceID, currency string, q Query, list func(context.Context) ([]Entry, error)) (Statement, error) {
	if strings.TrimSpace(balanceID) == "" || currency == "" {
		return Statement{}, ErrWalletNotFound
	}
	ledgerBalance, err := ledger.GetBalance(balanceID)
	if err != nil {
		return Statement{}, fmt.Errorf("read authoritative ledger balance: %w", err)
	}
	if ledgerBalance == nil || ledgerBalance.Precision <= 0 || ledgerBalance.Currency != currency {
		return Statement{}, errors.New("ledger returned an invalid wallet balance")
	}
	amount, ok := new(big.Int).SetString(ledgerBalance.Amount, 10)
	if !ok {
		return Statement{}, errors.New("ledger returned an invalid precise balance")
	}
	entries, err := list(ctx)
	if err != nil {
		return Statement{}, err
	}
	return Statement{WalletID: walletID, Currency: currency, Balance: Balance{Amount: amount.String(), Precision: ledgerBalance.Precision, Currency: currency}, Entries: entries, Limit: q.Limit, Offset: q.Offset, Source: "blnk_balance_and_application_posting_records"}, nil
}
func (s *Service) Balances(ctx context.Context, actorID string) ([]WalletBalance, error) {
	if s == nil || s.store == nil || s.ledger == nil || strings.TrimSpace(actorID) == "" {
		return nil, errors.New("invalid wallet balances request")
	}
	store, ok := s.store.(WalletListStore)
	if !ok {
		return nil, errors.New("wallet list store unavailable")
	}
	wallets, err := store.ListWalletsForOwner(ctx, actorID)
	if err != nil {
		return nil, fmt.Errorf("list customer wallets: %w", err)
	}
	if len(wallets) > 3 {
		return nil, errors.New("customer wallet count exceeds supported currencies")
	}
	result := make([]WalletBalance, 0, len(wallets))
	seen := make(map[string]struct{}, len(wallets))
	for _, wallet := range wallets {
		if wallet.ID == "" || wallet.Currency == "" || wallet.BalanceID == "" {
			return nil, errors.New("customer wallet is not fully provisioned")
		}
		if _, exists := seen[wallet.ID]; exists {
			return nil, errors.New("duplicate customer wallet")
		}
		seen[wallet.ID] = struct{}{}
		balance, err := s.ledger.GetBalance(wallet.BalanceID)
		if err != nil {
			return nil, fmt.Errorf("read authoritative balance for %s: %w", wallet.Currency, err)
		}
		if balance == nil || balance.Precision <= 0 || balance.Currency != wallet.Currency {
			return nil, errors.New("ledger returned an invalid wallet balance")
		}
		amount, ok := new(big.Int).SetString(balance.Amount, 10)
		if !ok {
			return nil, errors.New("ledger returned an invalid precise balance")
		}
		result = append(result, WalletBalance{WalletID: wallet.ID, Currency: wallet.Currency, Balance: Balance{Amount: amount.String(), Precision: balance.Precision, Currency: balance.Currency}})
	}
	return result, nil
}

func (s *Service) Statement(ctx context.Context, actorID, walletID string, q Query) (Statement, error) {
	if s == nil || s.store == nil || s.ledger == nil || strings.TrimSpace(actorID) == "" || !validQuery(walletID, q) {
		return Statement{}, errors.New("invalid statement request")
	}
	balanceID, currency, err := s.store.ResolveWallet(ctx, actorID, walletID)
	if err != nil {
		return Statement{}, ErrWalletNotFound
	}
	return statementResult(ctx, s.ledger, walletID, balanceID, currency, q, func(ctx context.Context) ([]Entry, error) {
		return s.store.ListEntries(ctx, actorID, walletID, q.Limit, q.Offset, q.From, q.To)
	})
}
func (s *Service) AdminStatement(ctx context.Context, walletID string, q Query) (Statement, error) {
	if s == nil || s.store == nil || s.ledger == nil || !validQuery(walletID, q) {
		return Statement{}, errors.New("invalid admin statement request")
	}
	store, ok := s.store.(AdminStore)
	if !ok {
		return Statement{}, errors.New("admin statement store unavailable")
	}
	balanceID, currency, err := store.ResolveWalletForAdmin(ctx, walletID)
	if err != nil {
		return Statement{}, ErrWalletNotFound
	}
	return statementResult(ctx, s.ledger, walletID, balanceID, currency, q, func(ctx context.Context) ([]Entry, error) {
		return store.ListAdminEntries(ctx, walletID, q.Limit, q.Offset, q.From, q.To)
	})
}

type LedgerClient interface {
	GetBalanceSnapshot(string) (*ledger.BalanceSnapshot, error)
}
type BlnkLedger struct{ client LedgerClient }

func NewBlnkLedger(client LedgerClient) BlnkLedger { return BlnkLedger{client: client} }
func (b BlnkLedger) GetBalance(id string) (*Balance, error) {
	if b.client == nil {
		return nil, errors.New("ledger client unavailable")
	}
	v, err := b.client.GetBalanceSnapshot(id)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, errors.New("ledger returned empty balance")
	}
	return &Balance{Amount: v.Amount, Precision: v.Precision, Currency: v.Currency}, nil
}
