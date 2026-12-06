package transfers

import (
	"context"
	"errors"
	"math/big"
	"testing"

	blnkgo "github.com/blnkfinance/blnk-go"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/ledger"
)

type fakeStore struct {
	transfer Transfer
	exists   bool
	updates  int
}

func (s *fakeStore) Reserve(_ context.Context, in Transfer) (Transfer, bool, error) {
	if s.exists {
		return s.transfer, false, nil
	}
	s.transfer, s.exists = in, true
	return in, true, nil
}
func (s *fakeStore) Update(_ context.Context, id, status, txnID string) error {
	s.transfer.Status, s.transfer.BlnkTransactionID = status, txnID
	s.updates++
	return nil
}

type fakeLedger struct {
	created         int
	createErr       error
	lookup          *blnkgo.Transaction
	lookupErr       error
	createReference string
}

func (l *fakeLedger) CreateTransaction(req ledger.TransactionRequest) (*blnkgo.Transaction, error) {
	l.created++
	l.createReference = req.Reference
	if l.createErr != nil {
		return nil, l.createErr
	}
	return &blnkgo.Transaction{TransactionID: "txn_1", ParentTransaction: blnkgo.ParentTransaction{Reference: req.Reference, Status: "QUEUED"}}, nil
}
func (l *fakeLedger) GetTransactionByReference(string) (*blnkgo.Transaction, error) {
	return l.lookup, l.lookupErr
}

type fakeAuthorizer struct {
	source, destination string
	currency            string
	err                 error
}

func (a fakeAuthorizer) ResolveBalances(_ context.Context, _ string, _ string, _ string, currency string) (string, string, error) {
	if a.err != nil {
		return "", "", a.err
	}
	if a.currency != "" && a.currency != currency {
		return "", "", ErrUnauthorized
	}
	return a.source, a.destination, nil
}

type fakePolicies struct {
	policy Policy
	err    error
}

func (p fakePolicies) ActivePolicy(context.Context, string) (Policy, error) { return p.policy, p.err }
func testPolicy() fakePolicies {
	return fakePolicies{policy: Policy{Version: 1, Currency: "YER", Precision: 100, MinAmount: big.NewInt(1), MaxAmount: big.NewInt(100000000), RoundingMode: "reject"}}
}
func newTestService(store Store, ledgerClient Ledger, authorizer Authorizer) *Service {
	return NewService(store, ledgerClient, authorizer, testPolicy())
}

func validRequest() Request {
	return Request{ActorID: "actor-1", IdempotencyKey: "request-1", SourceWalletID: "wallet-a", DestinationWalletID: "wallet-b", Amount: big.NewInt(2500), Currency: "YER"}
}

func TestTransferCreatesQueuedLedgerTransactionAndPersistsPending(t *testing.T) {
	store := &fakeStore{}
	ledgerClient := &fakeLedger{}
	service := newTestService(store, ledgerClient, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	got, err := service.Transfer(context.Background(), validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusPending {
		t.Fatalf("expected pending, got %q", got.Status)
	}
	if got.BlnkTransactionID != "txn_1" {
		t.Fatalf("unexpected Blnk transaction ID: %q", got.BlnkTransactionID)
	}
	if ledgerClient.created != 1 || store.updates != 1 {
		t.Fatalf("expected one ledger post and persisted update; posts=%d updates=%d", ledgerClient.created, store.updates)
	}
	if got.Reference == "" || ledgerClient.createReference != got.Reference {
		t.Fatal("must post using the durable reference reserved before the ledger call")
	}
}

func TestTransferRejectsIdempotencyKeyReuseWithDifferentPayload(t *testing.T) {
	store := &fakeStore{exists: true, transfer: Transfer{ID: "transfer-1", ActorID: "actor-1", IdempotencyKey: "request-1", RequestFingerprint: "different", Status: StatusPending, Reference: "ref-existing"}}
	service := newTestService(store, &fakeLedger{}, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	_, err := service.Transfer(context.Background(), validRequest())
	if !errors.Is(err, ErrIdempotencyConflict) {
		t.Fatalf("expected idempotency conflict, got %v", err)
	}
}

func TestTransferRequiresWalletOwnershipAuthorization(t *testing.T) {
	store := &fakeStore{}
	service := newTestService(store, &fakeLedger{}, fakeAuthorizer{err: ErrUnauthorized})
	_, err := service.Transfer(context.Background(), validRequest())
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected authorization error, got %v", err)
	}
	if store.exists {
		t.Fatal("must not reserve or post a transfer before authorization")
	}
}

func TestTransferRejectsSameWallet(t *testing.T) {
	req := validRequest()
	req.DestinationWalletID = req.SourceWalletID
	service := newTestService(&fakeStore{}, &fakeLedger{}, fakeAuthorizer{source: "bln-a", destination: "bln-a"})
	_, err := service.Transfer(context.Background(), req)
	if !errors.Is(err, ErrInvalidTransfer) {
		t.Fatalf("expected invalid transfer, got %v", err)
	}
}

func TestTransferRejectsUnsupportedCurrency(t *testing.T) {
	req := validRequest()
	req.Currency = "EUR"
	service := newTestService(&fakeStore{}, &fakeLedger{}, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	if _, err := service.Transfer(context.Background(), req); !errors.Is(err, ErrInvalidTransfer) {
		t.Fatalf("expected unsupported currency to be rejected, got %v", err)
	}
}

func TestTransferDoesNotTreatQueuedAsCompleted(t *testing.T) {
	store := &fakeStore{}
	ledgerClient := &fakeLedger{}
	service := newTestService(store, ledgerClient, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	got, err := service.Transfer(context.Background(), validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if got.Status == StatusApplied {
		t.Fatal("QUEUED must never be reported as applied")
	}
}

func TestTransferRecoversWhenCreateResponseIsLost(t *testing.T) {
	store := &fakeStore{}
	ledgerClient := &fakeLedger{
		createErr: errors.New("connection reset after request write"),
		lookup:    &blnkgo.Transaction{TransactionID: "txn_recovered", ParentTransaction: blnkgo.ParentTransaction{Status: "APPLIED"}},
	}
	service := newTestService(store, ledgerClient, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	got, err := service.Transfer(context.Background(), validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusApplied || got.BlnkTransactionID != "txn_recovered" {
		t.Fatalf("expected recovered applied transaction, got %+v", got)
	}
	if ledgerClient.created != 1 {
		t.Fatalf("expected exactly one post, got %d", ledgerClient.created)
	}
}

func TestTransferReplaysPendingIdempotencyKeyWithoutPostingAgain(t *testing.T) {
	existing := Transfer{ID: "transfer-1", ActorID: "actor-1", IdempotencyKey: "request-1", RequestFingerprint: fingerprint(validRequest()), Reference: "wallet_ref", Status: StatusPending}
	store := &fakeStore{exists: true, transfer: existing}
	ledgerClient := &fakeLedger{}
	service := newTestService(store, ledgerClient, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	got, err := service.Transfer(context.Background(), validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != existing.ID || got.Status != StatusPending {
		t.Fatalf("unexpected idempotent replay: %+v", got)
	}
	if ledgerClient.created != 0 {
		t.Fatal("idempotent replay must not post a second transaction")
	}
}

func TestTransferResumesInitiatingRecordUsingOriginalReference(t *testing.T) {
	existing := Transfer{ID: "transfer-1", ActorID: "actor-1", IdempotencyKey: "request-1", RequestFingerprint: fingerprint(validRequest()), Reference: "wallet_original", Status: StatusInitiating, SourceBalanceID: "bln-a", DestinationBalanceID: "bln-b"}
	store := &fakeStore{exists: true, transfer: existing}
	ledgerClient := &fakeLedger{}
	service := newTestService(store, ledgerClient, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	got, err := service.Transfer(context.Background(), validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if got.Reference != existing.Reference || ledgerClient.createReference != existing.Reference {
		t.Fatal("recovery must reuse the original durable Blnk reference")
	}
	if ledgerClient.created != 1 {
		t.Fatalf("expected one idempotent retry, got %d", ledgerClient.created)
	}
}

func TestTransferRejectsCurrencyMismatchBeforeLedgerPost(t *testing.T) {
	store := &fakeStore{}
	ledgerClient := &fakeLedger{}
	service := newTestService(store, ledgerClient, fakeAuthorizer{source: "bln-a", destination: "bln-b", currency: "SAR"})
	_, err := service.Transfer(context.Background(), validRequest())
	if !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected currency authorization denial, got %v", err)
	}
	if store.exists || ledgerClient.created != 0 {
		t.Fatal("currency mismatch must not reserve or post a ledger transaction")
	}
}

func TestTransferUsesServerApprovedCurrencyPrecision(t *testing.T) {
	store := &fakeStore{}
	client := &fakeLedger{}
	service := NewService(store, client, fakeAuthorizer{source: "bln-a", destination: "bln-b"}, fakePolicies{policy: Policy{Version: 7, Currency: "YER", Precision: 3, MinAmount: big.NewInt(1), MaxAmount: big.NewInt(99999), RoundingMode: "reject"}})
	got, err := service.Transfer(context.Background(), validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if got.Precision != 3 || got.CurrencyPolicyVersion != 7 {
		t.Fatalf("policy not persisted: %+v", got)
	}
}
func TestTransferRejectsCurrencyWithoutApprovedPolicy(t *testing.T) {
	store := &fakeStore{}
	client := &fakeLedger{}
	service := NewService(store, client, fakeAuthorizer{source: "bln-a", destination: "bln-b"}, fakePolicies{err: errors.New("no approved policy")})
	if _, err := service.Transfer(context.Background(), validRequest()); !errors.Is(err, ErrInvalidTransfer) {
		t.Fatalf("expected policy rejection, got %v", err)
	}
	if store.exists || client.created != 0 {
		t.Fatal("missing policy must reject before reserving or posting")
	}
}
func TestTransferRejectsAmountOutsideApprovedPolicyBounds(t *testing.T) {
	service := NewService(&fakeStore{}, &fakeLedger{}, fakeAuthorizer{source: "bln-a", destination: "bln-b"}, fakePolicies{policy: Policy{Version: 2, Currency: "YER", Precision: 2, MinAmount: big.NewInt(10), MaxAmount: big.NewInt(100), RoundingMode: "reject"}})
	if _, err := service.Transfer(context.Background(), validRequest()); !errors.Is(err, ErrInvalidTransfer) {
		t.Fatalf("expected amount bounds rejection, got %v", err)
	}
}
