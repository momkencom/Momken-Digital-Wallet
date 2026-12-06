package statements

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeStore struct {
	balanceID, currency string
	entries             []Entry
	actor, wallet       string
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
