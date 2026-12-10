package transfers

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"sync"
	"testing"

	blnkgo "github.com/blnkfinance/blnk-go"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/ledger"
)

type fakeStore struct {
	mu       sync.Mutex
	locksMu  sync.Mutex
	locks    map[string]*sync.Mutex
	transfer Transfer
	exists   bool
	updates  int
}

func (s *fakeStore) Reserve(_ context.Context, in Transfer) (Transfer, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.exists {
		return s.transfer, false, nil
	}
	s.transfer, s.exists = in, true
	return in, true, nil
}
func (s *fakeStore) Update(_ context.Context, id, status, txnID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.transfer.Status = status
	if txnID != "" {
		s.transfer.BlnkTransactionID = txnID
	}
	s.updates++
	return nil
}
func (s *fakeStore) LockTransfer(_ context.Context, id string) (func(), error) {
	s.locksMu.Lock()
	if s.locks == nil {
		s.locks = make(map[string]*sync.Mutex)
	}
	lock := s.locks[id]
	if lock == nil {
		lock = &sync.Mutex{}
		s.locks[id] = lock
	}
	s.locksMu.Unlock()
	lock.Lock()
	return lock.Unlock, nil
}

type fakeLedger struct {
	created         int
	createErr       error
	lookup          *blnkgo.Transaction
	lookupErr       error
	createReference string
	createRequest   ledger.TransactionRequest
	commitCalls     int
	commitErr       error
	createStatus    string
	commitStatus    string
}

func (l *fakeLedger) CreateTransaction(req ledger.TransactionRequest) (*blnkgo.Transaction, error) {
	l.created++
	l.createReference = req.Reference
	l.createRequest = req
	if l.createErr != nil {
		return nil, l.createErr
	}
	status := l.createStatus
	if status == "" {
		status = "INFLIGHT"
	}
	return &blnkgo.Transaction{TransactionID: "txn_1", ParentTransaction: blnkgo.ParentTransaction{Reference: req.Reference, Status: blnkgo.PryTransactionStatus(status)}}, nil
}
func (l *fakeLedger) GetTransactionByReference(string) (*blnkgo.Transaction, error) {
	return l.lookup, l.lookupErr
}
func (l *fakeLedger) CommitInflight(id, reference string) (*blnkgo.Transaction, error) {
	l.commitCalls++
	if l.commitErr != nil {
		return nil, l.commitErr
	}
	status := l.commitStatus
	if status == "" {
		status = "APPLIED"
	}
	return &blnkgo.Transaction{TransactionID: id, ParentTransaction: blnkgo.ParentTransaction{Reference: reference, Status: blnkgo.PryTransactionStatus(status)}}, nil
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

func TestTransferHoldsFundsThenCommitsAndPersistsApplied(t *testing.T) {
	store := &fakeStore{}
	ledgerClient := &fakeLedger{}
	service := newTestService(store, ledgerClient, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	got, err := service.Transfer(context.Background(), validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != StatusApplied {
		t.Fatalf("expected applied, got %q", got.Status)
	}
	if got.BlnkTransactionID != "txn_1" {
		t.Fatalf("unexpected Blnk transaction ID: %q", got.BlnkTransactionID)
	}
	if ledgerClient.created != 1 || ledgerClient.commitCalls != 1 || store.updates != 1 {
		t.Fatalf("expected one hold, one commit and persisted update; holds=%d commits=%d updates=%d", ledgerClient.created, ledgerClient.commitCalls, store.updates)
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
	ledgerClient := &fakeLedger{createStatus: "QUEUED"}
	service := newTestService(store, ledgerClient, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	got, err := service.Transfer(context.Background(), validRequest())
	if !errors.Is(err, ErrOutcomeUnknown) || got.Status != StatusUnknown {
		t.Fatalf("queued transfer must be marked unknown until the hold is confirmed, got %+v, %v", got, err)
	}
	if ledgerClient.commitCalls != 0 || store.transfer.Status != StatusUnknown {
		t.Fatal("queued transaction must not be treated as held or committed")
	}
}

func TestAmbiguousCreateIsNeverPostedAgain(t *testing.T) {
	store := &fakeStore{}
	ledgerClient := &fakeLedger{createErr: errors.New("connection lost"), lookupErr: errors.New("not found")}
	service := newTestService(store, ledgerClient, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	first, err := service.Transfer(context.Background(), validRequest())
	if !errors.Is(err, ErrOutcomeUnknown) || first.Status != StatusUnknown {
		t.Fatalf("expected unknown outcome, got %+v %v", first, err)
	}
	ledgerClient.createErr = nil
	ledgerClient.lookupErr = errors.New("still not found")
	second, err := service.Transfer(context.Background(), validRequest())
	if !errors.Is(err, ErrOutcomeUnknown) || second.ID != first.ID {
		t.Fatalf("expected same unknown transfer, got %+v %v", second, err)
	}
	if ledgerClient.created != 1 {
		t.Fatalf("ambiguous request must never be posted twice; posts=%d", ledgerClient.created)
	}
}

func TestCommitFailureReturnsReconciliationReference(t *testing.T) {
	store := &fakeStore{}
	ledgerClient := &fakeLedger{commitErr: errors.New("commit response lost"), lookupErr: errors.New("not found")}
	service := newTestService(store, ledgerClient, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	got, err := service.Transfer(context.Background(), validRequest())
	if !errors.Is(err, ErrOutcomeUnknown) || got.ID == "" || got.Status != StatusUnknown {
		t.Fatalf("expected durable unknown transfer, got %+v %v", got, err)
	}
	if store.transfer.Status != StatusUnknown {
		t.Fatalf("expected persisted unknown state, got %s", store.transfer.Status)
	}
}

func TestCommitQueuedResultIsUnknownUntilSettlementConfirmed(t *testing.T) {
	store := &fakeStore{}
	ledgerClient := &fakeLedger{commitStatus: "QUEUED"}
	service := newTestService(store, ledgerClient, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	got, err := service.Transfer(context.Background(), validRequest())
	if !errors.Is(err, ErrOutcomeUnknown) || got.Status != StatusUnknown || store.transfer.Status != StatusUnknown {
		t.Fatalf("queued commit must require reconciliation, got %+v %v", got, err)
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
	ledgerClient := &fakeLedger{lookup: &blnkgo.Transaction{TransactionID: "txn_existing", ParentTransaction: blnkgo.ParentTransaction{Status: "INFLIGHT"}}}
	service := newTestService(store, ledgerClient, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	got, err := service.Transfer(context.Background(), validRequest())
	if err != nil {
		t.Fatal(err)
	}
	if got.Reference != existing.Reference || ledgerClient.created != 0 || ledgerClient.commitCalls != 1 {
		t.Fatal("recovery must reuse the original held transaction and commit it without creating another")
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

func TestConcurrentSameIdempotencyKeyCreatesAndCommitsOnlyOnce(t *testing.T) {
	store := &fakeStore{}
	ledgerClient := &fakeLedger{}
	service := newTestService(store, ledgerClient, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	const callers = 8
	start := make(chan struct{})
	results := make(chan Transfer, callers)
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			got, err := service.Transfer(context.Background(), validRequest())
			results <- got
			errs <- err
		}()
	}
	close(start)
	wg.Wait()
	close(results)
	close(errs)
	var transferID string
	for got := range results {
		if got.Status != StatusApplied {
			t.Fatalf("concurrent replay returned non-final transfer: %+v", got)
		}
		if transferID == "" {
			transferID = got.ID
		} else if got.ID != transferID {
			t.Fatalf("idempotency key produced multiple transfer IDs: %q and %q", transferID, got.ID)
		}
	}
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent transfer failed: %v", err)
		}
	}
	if ledgerClient.created != 1 || ledgerClient.commitCalls != 1 {
		t.Fatalf("same idempotency key must produce one ledger create and commit; creates=%d commits=%d", ledgerClient.created, ledgerClient.commitCalls)
	}
}

func TestTransferSupportsDedicatedPurchaseRefundReferenceNamespace(t *testing.T) {
	store := &fakeStore{}
	client := &fakeLedger{}
	req := validRequest()
	req.ReferencePrefix = "purchase_refund_"
	req.ParentOperationID = "purchase-1"
	service := newTestService(store, client, fakeAuthorizer{source: "bln-merchant", destination: "bln-customer"})
	got, err := service.Transfer(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(got.Reference, "purchase_refund_") || client.createRequest.MetaData["momken_purchase_refund_id"] != got.ID || client.createRequest.MetaData["momken_purchase_id"] != "purchase-1" {
		t.Fatalf("refund ledger posting must use its own durable reference and metadata namespace: %+v %#v", got, client.createRequest.MetaData)
	}
}

func TestTransferRejectsUnknownReferenceNamespace(t *testing.T) {
	store := &fakeStore{}
	req := validRequest()
	req.ReferencePrefix = "admin_adjustment_"
	service := newTestService(store, &fakeLedger{}, fakeAuthorizer{source: "bln-a", destination: "bln-b"})
	if _, err := service.Transfer(context.Background(), req); !errors.Is(err, ErrInvalidTransfer) {
		t.Fatalf("unknown operation namespace must be rejected, got %v", err)
	}
	if store.exists {
		t.Fatal("unsupported operation namespace must not reserve a financial operation")
	}
}
