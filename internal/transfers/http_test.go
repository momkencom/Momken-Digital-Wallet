package transfers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/recipients"
)

type transferAuthStore struct {
	user    auth.User
	session auth.Session
}

func (s *transferAuthStore) CreateUserWithSession(_ context.Context, u auth.User, session auth.Session) (auth.User, error) {
	s.user = u
	s.session = session
	return u, nil
}
func (s *transferAuthStore) UserByEmail(context.Context, string) (auth.User, error) {
	return s.user, nil
}
func (s *transferAuthStore) UserByID(context.Context, string) (auth.User, error) { return s.user, nil }
func (s *transferAuthStore) CreateSessionWithAudit(_ context.Context, session auth.Session, _, _ string) error {
	s.session = session
	return nil
}
func (s *transferAuthStore) SessionByTokenHash(context.Context, string) (auth.Session, error) {
	return s.session, nil
}
func (s *transferAuthStore) RevokeSessionWithAudit(context.Context, string, string) error { return nil }

type fakeRecipientResolver struct{ got recipients.Identifier }

func (r *fakeRecipientResolver) ResolveRecipientWallet(_ context.Context, id recipients.Identifier, _ string) (string, error) {
	r.got = id
	return "wallet-b", nil
}

func TestTransferHandlerAcceptsYemenNineDigitMobileAndHidesLedgerIDs(t *testing.T) {
	store := &transferAuthStore{}
	authService := auth.NewService(store, nil)
	login, err := authService.Register(context.Background(), "sender@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	transferStore := &fakeStore{}
	service := newTestService(transferStore, &fakeLedger{}, fakeAuthorizer{source: "blnk-source", destination: "blnk-destination"})
	resolver := &fakeRecipientResolver{}
	handler := NewHandler(authService, service, resolver)
	body := `{"source_wallet_id":"wallet-a","destination":"712345678","amount":"2500","currency":"YER","description":"family transfer"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/transfers", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	req.Header.Set("Idempotency-Key", "transfer-001")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusCreated {
		t.Fatalf("unexpected status %d: %s", response.Code, response.Body.String())
	}
	if resolver.got.Type != recipients.IdentifierMobile || resolver.got.Value != "+967712345678" {
		t.Fatalf("mobile was not normalized: %+v", resolver.got)
	}
	var result map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result["status"] != StatusApplied || result["amount"] != "2500" {
		t.Fatalf("unexpected transfer response: %#v", result)
	}
	for _, forbidden := range []string{"source_balance_id", "destination_balance_id", "blnk_transaction_id", "reference"} {
		if _, exists := result[forbidden]; exists {
			t.Fatalf("response must not expose %s", forbidden)
		}
	}
}

func TestTransferHandlerRequiresAuthentication(t *testing.T) {
	handler := NewHandler(auth.NewService(&transferAuthStore{}, nil), newTestService(&fakeStore{}, &fakeLedger{}, fakeAuthorizer{source: "a", destination: "b"}), &fakeRecipientResolver{})
	req := httptest.NewRequest(http.MethodPost, "/v1/transfers", strings.NewReader(`{}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", response.Code)
	}
}
