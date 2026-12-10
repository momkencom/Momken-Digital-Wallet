package statements

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/ledger"
)

type fakeStore struct {
	balanceID, currency string
	entries             []Entry
	actor, wallet       string
	wallets             []WalletReference
	counterparties      map[string]Counterparty
}

func (s *fakeStore) ResolveWallet(_ context.Context, actor, wallet string) (string, string, error) {
	s.actor, s.wallet = actor, wallet
	if s.balanceID == "" {
		return "", "", ErrWalletNotFound
	}
	return s.balanceID, s.currency, nil
}
func (s *fakeStore) ListEntries(_ context.Context, actor, wallet string, limit, offset int, from, to time.Time) ([]Entry, error) {
	s.actor, s.wallet = actor, wallet
	if limit < 1 {
		return nil, errors.New("bad limit")
	}
	start := offset
	if start > len(s.entries) {
		start = len(s.entries)
	}
	end := start + limit
	if end > len(s.entries) {
		end = len(s.entries)
	}
	return s.entries[start:end], nil
}

func (s *fakeStore) ResolveCounterparties(_ context.Context, balanceIDs []string) (map[string]Counterparty, error) {
	result := make(map[string]Counterparty, len(balanceIDs))
	for _, id := range balanceIDs {
		if value, ok := s.counterparties[id]; ok {
			result[id] = value
		}
	}
	return result, nil
}

type fakeLedger struct {
	balance *Balance
	err     error
	id      string
}

func (l *fakeLedger) GetBalance(id string) (*Balance, error) { l.id = id; return l.balance, l.err }
func TestStatementScopesEntriesToActorWalletAndReturnsOnlyAppliedMovements(t *testing.T) {
	now := time.Now().UTC()
	store := &fakeStore{balanceID: "bln_wallet", currency: "YER", entries: []Entry{{ID: "tr1", Direction: "credit", Amount: "1000", Precision: 2, Currency: "YER", Status: "applied", CreatedAt: now}}}
	ledger := &fakeLedger{balance: &Balance{Amount: "1000", Precision: 2, Currency: "YER"}}
	svc := NewService(store, ledger)
	got, err := svc.Statement(context.Background(), "user1", "wallet1", Query{Limit: 20})
	if err != nil || len(got.Entries) != 1 || got.Balance.Amount != "1000" || store.actor != "user1" || store.wallet != "wallet1" || ledger.id != "bln_wallet" {
		t.Fatalf("unexpected statement: %+v %v", got, err)
	}
}
func TestStatementRejectsWalletNotOwnedByActor(t *testing.T) {
	store := &fakeStore{}
	svc := NewService(store, &fakeLedger{})
	if _, err := svc.Statement(context.Background(), "user-other", "wallet1", Query{Limit: 20}); !errors.Is(err, ErrWalletNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
}
func TestStatementFailsClosedWhenLedgerBalanceUnavailable(t *testing.T) {
	store := &fakeStore{balanceID: "bln_wallet", currency: "USD"}
	svc := NewService(store, &fakeLedger{err: errors.New("ledger down")})
	if _, err := svc.Statement(context.Background(), "user1", "wallet1", Query{Limit: 20}); err == nil {
		t.Fatal("expected ledger error")
	}
}

func (s *fakeStore) ResolveWalletForAdmin(_ context.Context, wallet string) (string, string, error) {
	s.wallet = wallet
	if s.balanceID == "" {
		return "", "", ErrWalletNotFound
	}
	return s.balanceID, s.currency, nil
}
func (s *fakeStore) ListAdminEntries(_ context.Context, wallet string, limit, offset int, from, to time.Time) ([]Entry, error) {
	s.wallet = wallet
	if limit < 1 {
		return nil, errors.New("bad limit")
	}
	start := offset
	if start > len(s.entries) {
		start = len(s.entries)
	}
	end := start + limit
	if end > len(s.entries) {
		end = len(s.entries)
	}
	return s.entries[start:end], nil
}

func TestAdminStatementCanReadWalletWithoutImpersonatingItsOwner(t *testing.T) {
	now := time.Now().UTC()
	store := &fakeStore{balanceID: "blnk_customer_wallet", currency: "YER", entries: []Entry{{ID: "tr_admin", Direction: "debit", Amount: "2500", Precision: 2, Currency: "YER", Status: "applied", CreatedAt: now}}}
	ledger := &fakeLedger{balance: &Balance{Amount: "7500", Precision: 2, Currency: "YER"}}
	service := NewService(store, ledger)
	got, err := service.AdminStatement(context.Background(), "wallet-customer-1", Query{Limit: 25})
	if err != nil || got.WalletID != "wallet-customer-1" || len(got.Entries) != 1 || store.wallet != "wallet-customer-1" || ledger.id != "blnk_customer_wallet" {
		t.Fatalf("admin statement should read the selected wallet: %+v %v", got, err)
	}
}

func (s *fakeStore) ListWalletsForOwner(_ context.Context, actor string) ([]WalletReference, error) {
	s.actor = actor
	return s.wallets, nil
}

func TestBalancesReturnsAuthoritativeExactBalancesForOwnedReadyWallets(t *testing.T) {
	store := &fakeStore{wallets: []WalletReference{{ID: "wlt_yer", Currency: "YER", BalanceID: "private_yer"}, {ID: "wlt_usd", Currency: "USD", BalanceID: "private_usd"}}}
	ledger := &multiBalanceLedger{balances: map[string]*Balance{"private_yer": {Amount: "123456", Precision: 2, Currency: "YER"}, "private_usd": {Amount: "8900", Precision: 2, Currency: "USD"}}}
	service := NewService(store, ledger)
	got, err := service.Balances(context.Background(), "customer-1")
	if err != nil || len(got) != 2 || got[0].Balance.Amount != "123456" || got[1].Balance.Amount != "8900" || store.actor != "customer-1" {
		t.Fatalf("unexpected wallet balances: %+v, %v", got, err)
	}
	if ledger.ids[0] != "private_yer" || ledger.ids[1] != "private_usd" {
		t.Fatalf("wrong ledger balances requested: %+v", ledger.ids)
	}
}

func TestBalancesFailsClosedWhenAnyLedgerBalanceIsUnavailable(t *testing.T) {
	store := &fakeStore{wallets: []WalletReference{{ID: "wlt_yer", Currency: "YER", BalanceID: "private_yer"}, {ID: "wlt_usd", Currency: "USD", BalanceID: "private_usd"}}}
	ledger := &multiBalanceLedger{balances: map[string]*Balance{"private_yer": {Amount: "100", Precision: 2, Currency: "YER"}}, errors: map[string]error{"private_usd": errors.New("ledger unavailable")}}
	if _, err := NewService(store, ledger).Balances(context.Background(), "customer-1"); err == nil {
		t.Fatal("expected entire balance summary to fail closed")
	}
}

func TestBalancesRejectsLedgerCurrencyMismatch(t *testing.T) {
	store := &fakeStore{wallets: []WalletReference{{ID: "wlt_yer", Currency: "YER", BalanceID: "private_yer"}}}
	ledger := &multiBalanceLedger{balances: map[string]*Balance{"private_yer": {Amount: "100", Precision: 2, Currency: "USD"}}}
	if _, err := NewService(store, ledger).Balances(context.Background(), "customer-1"); err == nil {
		t.Fatal("expected currency mismatch to fail closed")
	}
}

type multiBalanceLedger struct {
	balances map[string]*Balance
	errors   map[string]error
	ids      []string
}

func (l *multiBalanceLedger) GetBalance(id string) (*Balance, error) {
	l.ids = append(l.ids, id)
	if err := l.errors[id]; err != nil {
		return nil, err
	}
	return l.balances[id], nil
}

func TestStatementIdentifiesBalanceAndPostingHistorySources(t *testing.T) {
	store := &fakeStore{balanceID: "bln_wallet", currency: "YER"}
	ledger := &fakeLedger{balance: &Balance{Amount: "100", Precision: 2, Currency: "YER"}}
	got, err := NewService(store, ledger).Statement(context.Background(), "user1", "wallet1", Query{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != "blnk_balance_and_application_posting_records" {
		t.Fatalf("statement source must distinguish authoritative Blnk balance from application history, got %q", got.Source)
	}
}

type fakeStatementLedger struct {
	*fakeLedger
	transactions []ledger.TransactionSnapshot
	total        int64
	listErr      error
	balanceID    string
	limit        int
	offset       int
}

func (l *fakeStatementLedger) ListBalanceTransactions(balanceID string, limit, offset int, from, to time.Time) ([]ledger.TransactionSnapshot, int64, error) {
	l.balanceID, l.limit, l.offset = balanceID, limit, offset
	return l.transactions, l.total, l.listErr
}

func TestStatementUsesBlnkTransactionFeedWhenDedicatedReaderIsConfigured(t *testing.T) {
	store := &fakeStore{balanceID: "bln_wallet", currency: "YER", counterparties: map[string]Counterparty{"bln_peer": {Name: "Peer One", MaskedAccountNumber: "••••••••6789"}}}
	now := time.Date(2026, 12, 10, 4, 0, 0, 0, time.UTC)
	ledgerReader := &fakeStatementLedger{
		fakeLedger: &fakeLedger{balance: &Balance{Amount: "9000", Precision: 2, Currency: "YER"}},
		transactions: []ledger.TransactionSnapshot{
			{Reference: "wallet_credit_1", PreciseAmount: "5000", Precision: 2, Currency: "YER", Source: "bln_peer", Destination: "bln_wallet", Status: "APPLIED", CreatedAt: now},
			{Reference: "wallet_debit_1", PreciseAmount: "1000", Precision: 2, Currency: "YER", Source: "bln_wallet", Destination: "bln_peer", Status: "APPLIED", CreatedAt: now.Add(-time.Minute)},
		},
		total: 12,
	}
	got, err := NewService(store, ledgerReader).Statement(context.Background(), "user1", "wallet1", Query{Limit: 2, Offset: 4})
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != "blnk_wallet_transactions" || got.TotalEntries == nil || *got.TotalEntries != 12 || len(got.Entries) != 2 {
		t.Fatalf("statement must identify the Blnk transaction feed and total: %+v", got)
	}
	if got.Entries[0].Direction != "credit" || got.Entries[1].Direction != "debit" || got.Entries[0].ID != "wallet_credit_1" {
		t.Fatalf("Blnk movements were not normalized into wallet directions: %#v", got.Entries)
	}
	if got.Entries[0].CounterpartyName != "Peer One" || got.Entries[0].CounterpartyAccountNumberMasked != "••••••••6789" {
		t.Fatalf("Blnk wallet movement was not enriched with safe counterparty details: %#v", got.Entries[0])
	}
	if ledgerReader.balanceID != "bln_wallet" || ledgerReader.limit != 2 || ledgerReader.offset != 4 {
		t.Fatalf("wrong wallet-scoped ledger query: %+v", ledgerReader)
	}
}

func TestValidQueryCapsStatementOffsetToBoundedLedgerScan(t *testing.T) {
	if validQuery("wallet-1", Query{Limit: 100, Offset: 1001}) {
		t.Fatal("statement offset must not exceed the bounded Blnk pagination window")
	}
	if !validQuery("wallet-1", Query{Limit: 100, Offset: 1000}) {
		t.Fatal("maximum supported statement offset should remain valid")
	}
}

func TestStatementCombinesAtomicSplitLegsIntoOneWalletMovement(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	entries, err := entriesFromLedgerTransactions("bln-customer", "YER", []ledger.TransactionSnapshot{
		{Reference: "refund-leg-1", ParentTransactionID: "txn-refund-root", PreciseAmount: "5840", Precision: 2, Currency: "YER", Source: "bln-merchant", Destination: "bln-customer", Status: "APPLIED", CreatedAt: now},
		{Reference: "refund-leg-2", ParentTransactionID: "txn-refund-root", PreciseAmount: "160", Precision: 2, Currency: "YER", Source: "bln-fees", Destination: "bln-customer", Status: "APPLIED", CreatedAt: now},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Direction != "credit" || entries[0].Amount != "6000" || entries[0].LedgerParentTransactionID != "txn-refund-root" {
		t.Fatalf("atomic split legs must appear as one gross wallet movement: %#v", entries)
	}
}
