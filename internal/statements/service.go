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
	GrossAmount                     string    `json:"gross_amount,omitempty"`
	FeeAmount                       string    `json:"fee_amount,omitempty"`
	Precision                       int       `json:"precision"`
	Currency                        string    `json:"currency"`
	Description                     string    `json:"description"`
	CounterpartyName                string    `json:"counterparty_display_name,omitempty"`
	CounterpartyAccountNumberMasked string    `json:"counterparty_account_number_masked,omitempty"`
	CounterpartyBalanceID           string    `json:"-"`
	LedgerParentTransactionID       string    `json:"-"`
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
	WalletID     string  `json:"wallet_id"`
	Currency     string  `json:"currency"`
	Balance      Balance `json:"balance"`
	Entries      []Entry `json:"entries"`
	Limit        int     `json:"limit"`
	Offset       int     `json:"offset"`
	Source       string  `json:"entries_source"`
	TotalEntries *int64  `json:"total_entries,omitempty"`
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
	return strings.TrimSpace(walletID) != "" && q.Limit >= 1 && q.Limit <= 100 && q.Offset >= 0 && q.Offset <= 1000 && (q.From.IsZero() || q.To.IsZero() || !q.From.After(q.To))
}

type Counterparty struct {
	Name                string
	MaskedAccountNumber string
}

type CounterpartyResolver interface {
	ResolveCounterparties(context.Context, []string) (map[string]Counterparty, error)
}

func enrichCounterparties(ctx context.Context, store any, entries []Entry) ([]Entry, error) {
	resolver, ok := store.(CounterpartyResolver)
	ids := make([]string, 0, len(entries))
	seen := make(map[string]struct{}, len(entries))
	for _, entry := range entries {
		if entry.CounterpartyBalanceID == "" {
			continue
		}
		if _, exists := seen[entry.CounterpartyBalanceID]; exists {
			continue
		}
		seen[entry.CounterpartyBalanceID] = struct{}{}
		ids = append(ids, entry.CounterpartyBalanceID)
	}
	counterparties := map[string]Counterparty{}
	if ok && len(ids) > 0 {
		var err error
		counterparties, err = resolver.ResolveCounterparties(ctx, ids)
		if err != nil {
			return nil, fmt.Errorf("resolve statement counterparties: %w", err)
		}
	}
	for i := range entries {
		if counterparties[entries[i].CounterpartyBalanceID].Name != "" {
			counterparty := counterparties[entries[i].CounterpartyBalanceID]
			entries[i].CounterpartyName = counterparty.Name
			entries[i].CounterpartyAccountNumberMasked = counterparty.MaskedAccountNumber
		} else if strings.HasPrefix(entries[i].ID, "synthetic_") {
			entries[i].CounterpartyName = "Momken funding"
		}
		entries[i].CounterpartyBalanceID = ""
	}
	return entries, nil
}

type TransactionLister interface {
	ListBalanceTransactions(string, int, int, time.Time, time.Time) ([]ledger.TransactionSnapshot, int64, error)
}

type LedgerPostingEnricher interface {
	EnrichLedgerEntries(context.Context, string, []Entry) ([]Entry, error)
}

func enrichLedgerPostings(ctx context.Context, store any, balanceID string, entries []Entry) ([]Entry, error) {
	enricher, ok := store.(LedgerPostingEnricher)
	if !ok {
		return entries, nil
	}
	return enricher.EnrichLedgerEntries(ctx, balanceID, entries)
}

func statementResult(ctx context.Context, ledger Ledger, walletID, balanceID, currency string, q Query, list func(context.Context) ([]Entry, string, int64, error)) (Statement, error) {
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
	entries, source, totalEntries, err := list(ctx)
	if err != nil {
		return Statement{}, err
	}
	var total *int64
	if source == "blnk_wallet_transactions" && totalEntries >= 0 {
		total = &totalEntries
	}
	return Statement{WalletID: walletID, Currency: currency, Balance: Balance{Amount: amount.String(), Precision: ledgerBalance.Precision, Currency: currency}, Entries: entries, Limit: q.Limit, Offset: q.Offset, Source: source, TotalEntries: total}, nil
}

func otherBalanceID(balanceID string, transaction ledger.TransactionSnapshot) string {
	if transaction.Source == balanceID {
		return transaction.Destination
	}
	return transaction.Source
}

func entriesFromLedgerTransactions(balanceID, currency string, transactions []ledger.TransactionSnapshot) ([]Entry, error) {
	entries := make([]Entry, 0, len(transactions))
	groupIndexes := make(map[string]int, len(transactions))
	for _, transaction := range transactions {
		if transaction.Currency != currency || transaction.Precision <= 0 || transaction.Status != "APPLIED" {
			return nil, errors.New("Blnk returned a transaction outside the wallet statement currency or applied status")
		}
		amount, ok := new(big.Int).SetString(transaction.PreciseAmount, 10)
		if !ok || amount.Sign() <= 0 {
			return nil, errors.New("Blnk returned an invalid precise transaction amount")
		}
		direction := ""
		switch {
		case transaction.Source == balanceID && transaction.Destination != balanceID:
			direction = "debit"
		case transaction.Destination == balanceID && transaction.Source != balanceID:
			direction = "credit"
		default:
			return nil, errors.New("Blnk returned a transaction with an invalid wallet direction")
		}
		entry := Entry{
			ID: transaction.Reference, Direction: direction, Amount: amount.String(),
			GrossAmount: amount.String(), Precision: transaction.Precision, Currency: transaction.Currency,
			Description: transaction.Description, Status: strings.ToLower(transaction.Status),
			CreatedAt: transaction.CreatedAt, CounterpartyBalanceID: otherBalanceID(balanceID, transaction),
			LedgerParentTransactionID: transaction.ParentTransactionID,
		}
		if transaction.ParentTransactionID == "" {
			entries = append(entries, entry)
			continue
		}
		key := transaction.ParentTransactionID + "\x00" + direction
		if index, exists := groupIndexes[key]; exists {
			current, ok := new(big.Int).SetString(entries[index].Amount, 10)
			if !ok {
				return nil, errors.New("statement split aggregation encountered an invalid precise amount")
			}
			current.Add(current, amount)
			entries[index].Amount = current.String()
			entries[index].GrossAmount = current.String()
			if entries[index].CounterpartyBalanceID != entry.CounterpartyBalanceID {
				entries[index].CounterpartyBalanceID = ""
			}
			if entry.CreatedAt.After(entries[index].CreatedAt) {
				entries[index].CreatedAt = entry.CreatedAt
			}
			continue
		}
		groupIndexes[key] = len(entries)
		entries = append(entries, entry)
	}
	return entries, nil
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
	return statementResult(ctx, s.ledger, walletID, balanceID, currency, q, func(ctx context.Context) ([]Entry, string, int64, error) {
		if lister, ok := s.ledger.(TransactionLister); ok {
			transactions, total, err := lister.ListBalanceTransactions(balanceID, q.Limit, q.Offset, q.From, q.To)
			if err != nil {
				return nil, "", 0, fmt.Errorf("list authoritative Blnk wallet transactions: %w", err)
			}
			entries, err := entriesFromLedgerTransactions(balanceID, currency, transactions)
			if err != nil {
				return nil, "", 0, err
			}
			entries, err = enrichLedgerPostings(ctx, s.store, balanceID, entries)
			if err != nil {
				return nil, "", 0, fmt.Errorf("enrich Blnk wallet postings: %w", err)
			}
			entries, err = enrichCounterparties(ctx, s.store, entries)
			return entries, "blnk_wallet_transactions", total, err
		}
		entries, err := s.store.ListEntries(ctx, actorID, walletID, q.Limit, q.Offset, q.From, q.To)
		return entries, "blnk_balance_and_application_posting_records", 0, err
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
	return statementResult(ctx, s.ledger, walletID, balanceID, currency, q, func(ctx context.Context) ([]Entry, string, int64, error) {
		if lister, ok := s.ledger.(TransactionLister); ok {
			transactions, total, err := lister.ListBalanceTransactions(balanceID, q.Limit, q.Offset, q.From, q.To)
			if err != nil {
				return nil, "", 0, fmt.Errorf("list authoritative Blnk wallet transactions: %w", err)
			}
			entries, err := entriesFromLedgerTransactions(balanceID, currency, transactions)
			if err != nil {
				return nil, "", 0, err
			}
			entries, err = enrichLedgerPostings(ctx, s.store, balanceID, entries)
			if err != nil {
				return nil, "", 0, fmt.Errorf("enrich Blnk wallet postings: %w", err)
			}
			entries, err = enrichCounterparties(ctx, s.store, entries)
			return entries, "blnk_wallet_transactions", total, err
		}
		entries, err := store.ListAdminEntries(ctx, walletID, q.Limit, q.Offset, q.From, q.To)
		return entries, "blnk_balance_and_application_posting_records", 0, err
	})
}

type LedgerClient interface {
	GetBalanceSnapshot(string) (*ledger.BalanceSnapshot, error)
}
type StatementTransactionClient interface {
	ListTransactionsForBalance(string, int, int, time.Time, time.Time) ([]ledger.TransactionSnapshot, int64, error)
}
type BlnkLedger struct{ client LedgerClient }
type BlnkStatementLedger struct {
	BlnkLedger
	transactions StatementTransactionClient
}

func NewBlnkLedger(client LedgerClient) BlnkLedger {
	return BlnkLedger{client: client}
}

func NewBlnkStatementLedger(balanceClient LedgerClient, transactionClient StatementTransactionClient) BlnkStatementLedger {
	return BlnkStatementLedger{BlnkLedger: BlnkLedger{client: balanceClient}, transactions: transactionClient}
}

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

func (b BlnkStatementLedger) ListBalanceTransactions(balanceID string, limit, offset int, from, to time.Time) ([]ledger.TransactionSnapshot, int64, error) {
	if b.transactions == nil {
		return nil, 0, errors.New("Blnk statement transaction reader unavailable")
	}
	return b.transactions.ListTransactionsForBalance(balanceID, limit, offset, from, to)
}
