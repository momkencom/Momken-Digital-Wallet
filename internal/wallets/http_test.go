package wallets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type walletAuthMemoryStore struct {
	users    map[string]auth.User
	sessions map[string]auth.Session
}

func newWalletAuthMemoryStore() *walletAuthMemoryStore {
	return &walletAuthMemoryStore{users: map[string]auth.User{}, sessions: map[string]auth.Session{}}
}
func (s *walletAuthMemoryStore) CreateUserWithSession(_ context.Context, u auth.User, session auth.Session) (auth.User, error) {
	if u.Role == "customer" {
		verifiedAt := time.Now().UTC()
		u.PhoneE164 = "+967777454765"
		u.PhoneVerifiedAt = &verifiedAt
	}
	s.users[u.ID] = u
	s.sessions[session.TokenHash] = session
	return u, nil
}
func (s *walletAuthMemoryStore) UserByEmail(_ context.Context, email string) (auth.User, error) {
	for _, u := range s.users {
		if u.Email == email {
			return u, nil
		}
	}
	return auth.User{}, auth.ErrInvalidCredentials
}
func (s *walletAuthMemoryStore) UserByID(_ context.Context, id string) (auth.User, error) {
	u, ok := s.users[id]
	if !ok {
		return auth.User{}, auth.ErrInvalidCredentials
	}
	return u, nil
}
func (s *walletAuthMemoryStore) CreateSessionWithAudit(_ context.Context, session auth.Session, _, _ string) error {
	s.sessions[session.TokenHash] = session
	return nil
}
func (s *walletAuthMemoryStore) SessionByTokenHash(_ context.Context, hash string) (auth.Session, error) {
	session, ok := s.sessions[hash]
	if !ok {
		return auth.Session{}, auth.ErrUnauthenticated
	}
	return session, nil
}
func (s *walletAuthMemoryStore) RevokeSessionWithAudit(_ context.Context, hash, _ string) error {
	delete(s.sessions, hash)
	return nil
}

type countingProvisioningLedger struct{ calls int }

func (l *countingProvisioningLedger) CreateIdentity(string, string) (string, error) {
	l.calls++
	return "idt_test", nil
}
func (l *countingProvisioningLedger) CreateBalance(_, _, currency string) (string, error) {
	l.calls++
	return "bln_" + currency, nil
}

func TestWalletProvisioningHTTPRequiresBearerAuthentication(t *testing.T) {
	store := newWalletAuthMemoryStore()
	authService := auth.NewService(store, nil)
	ledger := &countingProvisioningLedger{}
	provisioning := NewProvisioningService(newFakeProvisioningStore(), ledger, "ldg_customer_wallets")
	handler := NewProvisioningHandler(authService, provisioning)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/wallets/provision", nil)
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected unauthorized, got %d: %s", recorder.Code, recorder.Body.String())
	}
	if ledger.calls != 0 {
		t.Fatalf("unauthenticated request reached Blnk: %d calls", ledger.calls)
	}
}

func TestWalletProvisioningHTTPReturnsCustomerWallets(t *testing.T) {
	store := newWalletAuthMemoryStore()
	authService := auth.NewService(store, nil)
	registered, err := authService.Register(context.Background(), "customer@example.com", "long-enough-password-123")
	if err != nil {
		t.Fatal(err)
	}
	ledger := &countingProvisioningLedger{}
	provisioning := NewProvisioningService(newFakeProvisioningStore(), ledger, "ldg_customer_wallets")
	handler := NewProvisioningHandler(authService, provisioning)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/v1/wallets/provision", nil)
	request.Header.Set("Authorization", "Bearer "+registered.Token)
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusCreated {
		t.Fatalf("expected created, got %d: %s", recorder.Code, recorder.Body.String())
	}
	var response struct {
		Wallets []Wallet `json:"wallets"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if len(response.Wallets) != 3 {
		t.Fatalf("expected three wallets, got %d", len(response.Wallets))
	}
	if ledger.calls != 4 {
		t.Fatalf("expected one identity and three balance calls, got %d", ledger.calls)
	}
	if response.Wallets[0].BlnkBalanceID != "" {
		t.Fatal("Blnk internal balance IDs must not be exposed in API response")
	}
}

func TestWalletProvisioningHandlerRejectsRevokedSession(t *testing.T) {
	store := newWalletAuthMemoryStore()
	authService := auth.NewService(store, nil)
	registered, err := authService.Register(context.Background(), "customer@example.com", "long-enough-password-123")
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(registered.Token))
	delete(store.sessions, hex.EncodeToString(hash[:]))
	handler := NewProvisioningHandler(authService, NewProvisioningService(newFakeProvisioningStore(), &countingProvisioningLedger{}, "ldg_customer_wallets"))
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/v1/wallets", nil)
	request.Header.Set("Authorization", "Bearer "+registered.Token)
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("expected revoked session to be rejected, got %d", recorder.Code)
	}
}
