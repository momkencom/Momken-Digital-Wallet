package syntheticfunding

import (
	"context"
	"errors"
	blnkgo "github.com/blnkfinance/blnk-go"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/ledger"
	"math/big"
	"testing"
)

type fakeStore struct {
	row     Funding
	exists  bool
	updates int
}

func (s *fakeStore) Reserve(_ context.Context, f Funding) (Funding, bool, error) {
	if s.exists {
		return s.row, false, nil
	}
	s.row = f
	s.exists = true
	return f, true, nil
}
func (s *fakeStore) Update(_ context.Context, id, status, txn string) error {
	s.row.Status = status
	s.row.BlnkTransactionID = txn
	s.updates++
	return nil
}

type fakeLedger struct {
	source    *blnkgo.LedgerBalance
	txn       *blnkgo.Transaction
	createErr error
	request   ledger.TransactionRequest
	creates   int
}

func (l *fakeLedger) GetBalance(id string, _ bool) (*blnkgo.LedgerBalance, error) {
	if l.source == nil {
		return nil, errors.New("missing source")
	}
	if id == "source-yer" {
		return l.source, nil
	}
	if id == "customer-1" {
		return &blnkgo.LedgerBalance{BalanceID: id, LedgerID: "dev-ledger", Currency: "YER", Balance: big.NewInt(0)}, nil
	}
	return nil, errors.New("unknown balance")
}
func (l *fakeLedger) CreateTransaction(r ledger.TransactionRequest) (*blnkgo.Transaction, error) {
	l.creates++
	l.request = r
	if l.createErr != nil {
		return nil, l.createErr
	}
	return &blnkgo.Transaction{TransactionID: "txn_1", ParentTransaction: blnkgo.ParentTransaction{Status: "QUEUED", Reference: r.Reference}}, nil
}
func (l *fakeLedger) GetTransactionByReference(string) (*blnkgo.Transaction, error) {
	return l.txn, nil
}

type fakeWallets struct {
	wallet Wallet
	err    error
}

func (w fakeWallets) ResolveActiveWallet(context.Context, string) (Wallet, error) {
	return w.wallet, w.err
}

type fakePolicies struct {
	policy Policy
	err    error
}

func (p fakePolicies) ActivePolicy(context.Context, string) (Policy, error) { return p.policy, p.err }
func setup() (*Service, *fakeStore, *fakeLedger) {
	store := &fakeStore{}
	l := &fakeLedger{source: &blnkgo.LedgerBalance{BalanceID: "source-yer", LedgerID: "dev-ledger", Currency: "YER", Indicator: "@synthetic_yer", MetaData: blnkgo.MetaData{"synthetic_source": true, "environment": "development"}, Balance: big.NewInt(100000)}}
	s := NewService(store, l, fakeWallets{wallet: Wallet{BalanceID: "customer-1", Currency: "YER", LedgerID: "dev-ledger", Status: "active"}}, fakePolicies{policy: Policy{Version: 1, Precision: 2, Currency: "YER", RoundingMode: "reject", MinAmount: big.NewInt(1), MaxAmount: big.NewInt(50000)}}, Settings{Enabled: true, LedgerID: "dev-ledger", SourceBalances: map[string]string{"YER": "source-yer"}})
	return s, store, l
}
func request() Request {
	return Request{ActorID: "admin-1", IdempotencyKey: "fund-001", WalletID: "wallet-1", Currency: "YER", Amount: big.NewInt(250)}
}
func TestFundingTransfersFromPreFundedSyntheticSourceWithoutOverdraft(t *testing.T) {
	s, store, l := setup()
	got, err := s.Fund(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusPending || store.updates != 1 {
		t.Fatalf("unexpected funding result: %+v", got)
	}
	if l.request.Source != "source-yer" || l.request.Destination != "customer-1" || l.request.MetaData["synthetic"] != true {
		t.Fatalf("synthetic source or metadata missing: %+v", l.request)
	}
}
func TestFundingRejectsDisabledFeature(t *testing.T) {
	s, _, _ := setup()
	s.settings.Enabled = false
	if _, err := s.Fund(context.Background(), request()); !errors.Is(err, ErrDisabled) {
		t.Fatalf("expected disabled, got %v", err)
	}
}
func TestFundingRejectsUnapprovedCurrencyPolicyBeforeLedgerWrite(t *testing.T) {
	s, store, l := setup()
	s.policies = fakePolicies{err: errors.New("no approved policy")}
	if _, err := s.Fund(context.Background(), request()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected policy rejection, got %v", err)
	}
	if store.exists || l.creates != 0 {
		t.Fatal("must not reserve or post without approved policy")
	}
}
func TestFundingRejectsSourceOutsideConfiguredDevelopmentLedger(t *testing.T) {
	s, _, l := setup()
	l.source.LedgerID = "production-ledger"
	if _, err := s.Fund(context.Background(), request()); !errors.Is(err, ErrDisabled) {
		t.Fatalf("expected source isolation failure, got %v", err)
	}
}
func TestFundingRejectsDestinationOutsideDevelopmentLedger(t *testing.T) {
	s, _, _ := setup()
	s.wallets = fakeWallets{wallet: Wallet{BalanceID: "customer-1", Currency: "YER", LedgerID: "production-ledger", Status: "active"}}
	if _, err := s.Fund(context.Background(), request()); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected destination isolation failure, got %v", err)
	}
}
func TestFundingRejectsInsufficientOrZeroSyntheticSource(t *testing.T) {
	s, _, l := setup()
	l.source.Balance = big.NewInt(0)
	if _, err := s.Fund(context.Background(), request()); !errors.Is(err, ErrDisabled) {
		t.Fatalf("expected empty source rejection, got %v", err)
	}
}

func TestFundingIdempotencyDoesNotPostTwice(t *testing.T) {
	s, store, l := setup()
	first, err := s.Fund(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Fund(context.Background(), request())
	if err != nil {
		t.Fatal(err)
	}
	if first.ID != second.ID || l.creates != 1 {
		t.Fatalf("expected idempotent replay; first=%+v second=%+v creates=%d", first, second, l.creates)
	}
	_ = store
}
func TestFundingRejectsIdempotencyKeyReuseWithDifferentAmount(t *testing.T) {
	s, _, _ := setup()
	if _, err := s.Fund(context.Background(), request()); err != nil {
		t.Fatal(err)
	}
	changed := request()
	changed.Amount = big.NewInt(300)
	if _, err := s.Fund(context.Background(), changed); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected idempotency conflict, got %v", err)
	}
}
func TestFundingRejectsSourceWithoutSyntheticMarker(t *testing.T) {
	s, _, l := setup()
	l.source.MetaData = blnkgo.MetaData{}
	if _, err := s.Fund(context.Background(), request()); !errors.Is(err, ErrDisabled) {
		t.Fatalf("expected source marker rejection, got %v", err)
	}
}
