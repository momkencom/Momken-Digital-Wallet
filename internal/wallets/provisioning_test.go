package wallets

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type fakeProvisioningStore struct {
	identityID    string
	identityState string
	wallets       map[string]Wallet
}

func newFakeProvisioningStore() *fakeProvisioningStore {
	return &fakeProvisioningStore{identityState: "not_started", wallets: map[string]Wallet{}}
}
func (s *fakeProvisioningStore) IdentityState(_ context.Context, _ string) (string, string, error) {
	return s.identityID, s.identityState, nil
}
func (s *fakeProvisioningStore) ClaimIdentity(_ context.Context, _ string) (bool, error) {
	if s.identityState != "not_started" {
		return false, nil
	}
	s.identityState = "creating"
	return true, nil
}
func (s *fakeProvisioningStore) MarkIdentityReady(_ context.Context, _, id string) error {
	s.identityID = id
	s.identityState = "ready"
	return nil
}
func (s *fakeProvisioningStore) MarkIdentityUnknown(_ context.Context, _ string) error {
	s.identityState = "unknown"
	return nil
}
func (s *fakeProvisioningStore) EnsureWallet(_ context.Context, userID, currency, id string) (Wallet, error) {
	key := userID + ":" + currency
	if wallet, ok := s.wallets[key]; ok {
		return wallet, nil
	}
	wallet := Wallet{ID: id, Currency: currency, Status: "frozen", ProvisioningState: "pending"}
	s.wallets[key] = wallet
	return wallet, nil
}
func (s *fakeProvisioningStore) ClaimWallet(_ context.Context, id string) (bool, error) {
	for key, w := range s.wallets {
		if w.ID == id && w.ProvisioningState == "pending" {
			w.ProvisioningState = "creating"
			s.wallets[key] = w
			return true, nil
		}
	}
	return false, nil
}
func (s *fakeProvisioningStore) MarkWalletReady(_ context.Context, id, balanceID string) error {
	for key, w := range s.wallets {
		if w.ID == id {
			w.BlnkBalanceID = balanceID
			w.Status = "active"
			w.ProvisioningState = "ready"
			s.wallets[key] = w
			return nil
		}
	}
	return errors.New("wallet missing")
}
func (s *fakeProvisioningStore) MarkWalletUnknown(_ context.Context, id string) error {
	for key, w := range s.wallets {
		if w.ID == id {
			w.ProvisioningState = "unknown"
			s.wallets[key] = w
			return nil
		}
	}
	return errors.New("wallet missing")
}
func (s *fakeProvisioningStore) ListWallets(_ context.Context, userID string) ([]Wallet, error) {
	out := []Wallet{}
	for key, w := range s.wallets {
		if len(key) > len(userID) && key[:len(userID)] == userID {
			out = append(out, w)
		}
	}
	return out, nil
}

type fakeProvisioningLedger struct {
	identityCalls int
	balanceCalls  []string
	failCurrency  string
	failIdentity  bool
}

func (l *fakeProvisioningLedger) CreateIdentity(userID, email string) (string, error) {
	l.identityCalls++
	if l.failIdentity {
		return "", errors.New("identity create timed out")
	}
	if userID == "" || email == "" {
		return "", errors.New("missing identity fields")
	}
	return "idt_test_identity", nil
}
func (l *fakeProvisioningLedger) CreateBalance(ledgerID, identityID, currency string) (string, error) {
	l.balanceCalls = append(l.balanceCalls, currency)
	if ledgerID == "" || identityID == "" {
		return "", errors.New("missing Blnk references")
	}
	if currency == l.failCurrency {
		return "", errors.New("provider timeout")
	}
	return "bln_" + currency, nil
}
func customer() auth.User {
	return auth.User{ID: "user-123", Email: "customer@example.com", Role: "customer", Status: "active"}
}

func TestProvisionCreatesOneIdentityAndThreeZeroBalanceWallets(t *testing.T) {
	store := newFakeProvisioningStore()
	ledger := &fakeProvisioningLedger{}
	service := NewProvisioningService(store, ledger, "ldg_customer_wallets")
	wallets, err := service.Provision(context.Background(), customer())
	if err != nil {
		t.Fatal(err)
	}
	if len(wallets) != 3 || ledger.identityCalls != 1 || len(ledger.balanceCalls) != 3 {
		t.Fatalf("unexpected provisioning result: wallets=%d identities=%d balances=%v", len(wallets), ledger.identityCalls, ledger.balanceCalls)
	}
	for _, currency := range []string{"YER", "SAR", "USD"} {
		wallet, ok := store.wallets["user-123:"+currency]
		if !ok || wallet.Status != "active" || wallet.ProvisioningState != "ready" || wallet.BlnkBalanceID != "bln_"+currency {
			t.Fatalf("wallet %s was not fully provisioned: %+v", currency, wallet)
		}
	}
}
func TestProvisionIsIdempotentAfterAllWalletsReady(t *testing.T) {
	store := newFakeProvisioningStore()
	ledger := &fakeProvisioningLedger{}
	service := NewProvisioningService(store, ledger, "ldg_customer_wallets")
	if _, err := service.Provision(context.Background(), customer()); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Provision(context.Background(), customer()); err != nil {
		t.Fatal(err)
	}
	if ledger.identityCalls != 1 || len(ledger.balanceCalls) != 3 {
		t.Fatalf("repeat provisioning must not call Blnk again: identities=%d balances=%v", ledger.identityCalls, ledger.balanceCalls)
	}
}
func TestProvisionStopsOnAmbiguousBalanceOutcomeAndNeverRetriesIt(t *testing.T) {
	store := newFakeProvisioningStore()
	ledger := &fakeProvisioningLedger{failCurrency: "SAR"}
	service := NewProvisioningService(store, ledger, "ldg_customer_wallets")
	if _, err := service.Provision(context.Background(), customer()); !errors.Is(err, ErrProvisioningNeedsReview) {
		t.Fatalf("expected manual review, got %v", err)
	}
	wallet := store.wallets["user-123:SAR"]
	if wallet.ProvisioningState != "unknown" || wallet.Status != "frozen" {
		t.Fatalf("ambiguous balance must remain frozen and unknown: %+v", wallet)
	}
	ledger.failCurrency = ""
	if _, err := service.Provision(context.Background(), customer()); !errors.Is(err, ErrProvisioningNeedsReview) {
		t.Fatalf("must not retry ambiguous Blnk create, got %v", err)
	}
	if fmt.Sprint(ledger.balanceCalls) != "[YER SAR]" {
		t.Fatalf("ambiguous operation was retried: %v", ledger.balanceCalls)
	}
}
func TestProvisionRejectsNonCustomerAndInactiveUsers(t *testing.T) {
	service := NewProvisioningService(newFakeProvisioningStore(), &fakeProvisioningLedger{}, "ldg_customer_wallets")
	user := customer()
	user.Role = "admin"
	if _, err := service.Provision(context.Background(), user); !errors.Is(err, ErrProvisioningNotAllowed) {
		t.Fatalf("expected role denial, got %v", err)
	}
	user = customer()
	user.Status = "suspended"
	if _, err := service.Provision(context.Background(), user); !errors.Is(err, ErrProvisioningNotAllowed) {
		t.Fatalf("expected suspended user denial, got %v", err)
	}
}
func TestProvisionRequiresConfiguredLedgerAndDependencies(t *testing.T) {
	if _, err := NewProvisioningService(newFakeProvisioningStore(), &fakeProvisioningLedger{}, "").Provision(context.Background(), customer()); !errors.Is(err, ErrProvisioningUnavailable) {
		t.Fatalf("expected missing ledger config, got %v", err)
	}
}

func TestProvisionStopsAfterAmbiguousIdentityOutcomeAndNeverRetriesIt(t *testing.T) {
	store := newFakeProvisioningStore()
	ledger := &fakeProvisioningLedger{failIdentity: true}
	service := NewProvisioningService(store, ledger, "ldg_customer_wallets")
	if _, err := service.Provision(context.Background(), customer()); !errors.Is(err, ErrProvisioningNeedsReview) {
		t.Fatalf("expected manual review, got %v", err)
	}
	if store.identityState != "unknown" || len(ledger.balanceCalls) != 0 {
		t.Fatalf("identity outcome must be unknown and no balances created: state=%s balances=%v", store.identityState, ledger.balanceCalls)
	}
	ledger.failIdentity = false
	if _, err := service.Provision(context.Background(), customer()); !errors.Is(err, ErrProvisioningNeedsReview) {
		t.Fatalf("ambiguous identity create must not be retried, got %v", err)
	}
	if ledger.identityCalls != 1 {
		t.Fatalf("identity create was retried %d times", ledger.identityCalls)
	}
}

func TestProvisionAllowsApprovedMerchantWallets(t *testing.T) {
	store := newFakeProvisioningStore()
	ledger := &fakeProvisioningLedger{}
	service := NewProvisioningService(store, ledger, "ldg_customer_wallets")
	user := customer()
	user.Role = "merchant"
	wallets, err := service.Provision(context.Background(), user)
	if err != nil {
		t.Fatalf("approved merchant must be able to provision settlement wallets: %v", err)
	}
	if len(wallets) != 3 || ledger.identityCalls != 1 || len(ledger.balanceCalls) != 3 {
		t.Fatalf("merchant wallet provisioning incomplete: wallets=%d identities=%d balances=%v", len(wallets), ledger.identityCalls, ledger.balanceCalls)
	}
}

type fakePhoneProvisioningLedger struct {
	*fakeProvisioningLedger
	phoneIdentityCalls int
	phone string
}
func (l *fakePhoneProvisioningLedger) CreateIdentityForPhone(userID,phoneE164 string)(string,error){
	l.phoneIdentityCalls++
	l.phone=phoneE164
	if userID=="" || phoneE164=="" {return "",errors.New("missing phone identity fields")}
	return "idt_phone_only",nil
}
func TestProvisionSupportsVerifiedPhoneWithoutFabricatedEmail(t *testing.T){
	store:=newFakeProvisioningStore()
	ledger:=&fakePhoneProvisioningLedger{fakeProvisioningLedger:&fakeProvisioningLedger{}}
	service:=NewProvisioningService(store,ledger,"ldg_customer_wallets")
	user:=customer()
	user.Email=""
	user.PhoneE164="+967777454765"
	verified:=time.Now().UTC()
	user.PhoneVerifiedAt=&verified
	wallets,err:=service.Provision(context.Background(),user)
	if err!=nil {t.Fatalf("phone-only user should provision: %v",err)}
	if len(wallets)!=3 || ledger.phoneIdentityCalls!=1 || ledger.phone!="+967777454765" || ledger.identityCalls!=0 {
		t.Fatalf("phone-only identity was not used exclusively: wallets=%d phoneCalls=%d emailCalls=%d phone=%q",len(wallets),ledger.phoneIdentityCalls,ledger.identityCalls,ledger.phone)
	}
}
func TestProvisionFailsClosedWhenPhoneIdentityCapabilityIsMissing(t *testing.T){
	store:=newFakeProvisioningStore()
	ledger:=&fakeProvisioningLedger{}
	service:=NewProvisioningService(store,ledger,"ldg_customer_wallets")
	user:=customer();user.Email="";user.PhoneE164="+967777454765"
	verified:=time.Now().UTC();user.PhoneVerifiedAt=&verified
	if _,err:=service.Provision(context.Background(),user);!errors.Is(err,ErrProvisioningNotAllowed){
		t.Fatalf("phone-only provisioning without phone identity support must fail closed: %v",err)
	}
	if ledger.identityCalls!=0 {t.Fatal("must not send an empty or fabricated email to Blnk")}
}

func TestProvisionRejectsPhoneOnlyUserWithoutVerifiedPhone(t *testing.T){
	user:=customer();user.Email="";user.PhoneE164="+967777454765";user.PhoneVerifiedAt=nil
	service:=NewProvisioningService(newFakeProvisioningStore(),&fakePhoneProvisioningLedger{fakeProvisioningLedger:&fakeProvisioningLedger{}},"ldg_customer_wallets")
	if _,err:=service.Provision(context.Background(),user);!errors.Is(err,ErrProvisioningNotAllowed){
		t.Fatalf("phone-only provisioning requires a verified phone: %v",err)
	}
}
