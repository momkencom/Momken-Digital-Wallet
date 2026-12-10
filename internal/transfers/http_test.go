package transfers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/recipients"
)

type transferAuthStore struct {
	user    auth.User
	session auth.Session
}

func (s *transferAuthStore) CreateUserWithSession(_ context.Context, u auth.User, session auth.Session) (auth.User, error) {
	if u.Role == "customer" {
		verifiedAt := time.Now().UTC()
		u.PhoneE164 = "+967777454765"
		u.PhoneVerifiedAt = &verifiedAt
	}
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

type fakeRecipientResolver struct {
	got           recipients.Identifier
	lookupErr     error
	lookupDetails recipients.Details
}

func (r *fakeRecipientResolver) ResolveRecipientWallet(_ context.Context, id recipients.Identifier, _ string) (string, error) {
	r.got = id
	return "wallet-b", nil
}
func (r *fakeRecipientResolver) LookupRecipient(_ context.Context, actorID string, id recipients.Identifier, currency string) (recipients.Details, error) {
	r.got = id
	if r.lookupErr != nil {
		return recipients.Details{}, r.lookupErr
	}
	if r.lookupDetails.DisplayName != "" {
		return r.lookupDetails, nil
	}
	return recipients.Details{DisplayName: "Recipient Name", AccountNumber: "123456789012", Currency: currency}, nil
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

func TestTransferRequiresAuthenticationBeforeCheckingDisabledExecutor(t *testing.T) {
	a := auth.NewService(&transferAuthStore{}, nil)
	h := NewHandler(a, nil, nil)
	req := httptest.NewRequest(http.MethodPost, "/v1/transfers", strings.NewReader("{}"))
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated transfer must return 401 even when execution is disabled, got %d", res.Code)
	}
	store := &transferAuthStore{}
	a = auth.NewService(store, nil)
	login, err := a.Register(context.Background(), "disabled-transfer@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	h = NewHandler(a, nil, nil)
	req = httptest.NewRequest(http.MethodPost, "/v1/transfers", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("authenticated transfer must report disabled executor as 503, got %d", res.Code)
	}
}

func TestRecipientLookupReturnsOnlySafeConfirmationDetails(t *testing.T) {
	store := &transferAuthStore{}
	authService := auth.NewService(store, nil)
	login, err := authService.Register(context.Background(), "recipient-lookup@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	resolver := &fakeRecipientResolver{}
	handler := NewHandler(authService, nil, resolver)
	req := httptest.NewRequest(http.MethodPost, "/v1/recipients/lookup", strings.NewReader(`{"identifier":"712345678","currency":"YER"}`))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body.String())
	}
	if resolver.got.Type != recipients.IdentifierMobile || resolver.got.Value != "+967712345678" {
		t.Fatalf("recipient identifier was not normalized: %+v", resolver.got)
	}
	var body map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(body)
	for _, forbidden := range []string{"123456789012", "wallet_id", "email", "phone_e164", "balance_id"} {
		if strings.Contains(string(encoded), forbidden) {
			t.Fatalf("lookup response exposed %q: %s", forbidden, encoded)
		}
	}
	var recipient struct {
		Recipient struct {
			DisplayName         string `json:"display_name"`
			AccountNumberMasked string `json:"account_number_masked"`
			Currency            string `json:"currency"`
		} `json:"recipient"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &recipient); err != nil {
		t.Fatal(err)
	}
	if recipient.Recipient.DisplayName != "Recipient Name" || recipient.Recipient.AccountNumberMasked != "••••••••9012" || recipient.Recipient.Currency != "YER" {
		t.Fatalf("unexpected recipient confirmation: %+v", recipient.Recipient)
	}
}

func TestRecipientLookupRequiresCustomerAuthenticationAndStrictInput(t *testing.T) {
	handler := NewHandler(auth.NewService(&transferAuthStore{}, nil), nil, &fakeRecipientResolver{})
	unauthorized := httptest.NewRequest(http.MethodPost, "/v1/recipients/lookup", strings.NewReader(`{"identifier":"123456789012","currency":"YER"}`))
	unauthorizedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unauthorizedResponse, unauthorized)
	if unauthorizedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauthorizedResponse.Code)
	}
	store := &transferAuthStore{}
	authService := auth.NewService(store, nil)
	login, err := authService.Register(context.Background(), "recipient-admin@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store.user.Role = "admin"
	adminHandler := NewHandler(authService, nil, &fakeRecipientResolver{})
	adminRequest := httptest.NewRequest(http.MethodPost, "/v1/recipients/lookup", strings.NewReader(`{"identifier":"123456789012","currency":"YER"}`))
	adminRequest.Header.Set("Authorization", "Bearer "+login.Token)
	adminResponse := httptest.NewRecorder()
	adminHandler.ServeHTTP(adminResponse, adminRequest)
	if adminResponse.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", adminResponse.Code)
	}
	customerStore := &transferAuthStore{}
	customerAuth := auth.NewService(customerStore, nil)
	customerLogin, err := customerAuth.Register(context.Background(), "recipient-customer@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	customerHandler := NewHandler(customerAuth, nil, &fakeRecipientResolver{})
	for _, body := range []string{`{"identifier":"bad","currency":"YER"}`, `{"identifier":"123456789012","currency":"BTC"}`, `{"identifier":"123456789012","currency":"YER","user_id":"victim"}`} {
		req := httptest.NewRequest(http.MethodPost, "/v1/recipients/lookup", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+customerLogin.Token)
		response := httptest.NewRecorder()
		customerHandler.ServeHTTP(response, req)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d", body, response.Code)
		}
	}
}

func TestRecipientLookupMapsNotFoundRateLimitAndDependencyFailure(t *testing.T) {
	store := &transferAuthStore{}
	authService := auth.NewService(store, nil)
	login, err := authService.Register(context.Background(), "recipient-errors@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name      string
		lookupErr error
		want      int
	}{
		{name: "not found", lookupErr: recipients.ErrRecipientNotFound, want: http.StatusNotFound},
		{name: "rate limited", lookupErr: recipients.ErrLookupRateLimited, want: http.StatusTooManyRequests},
		{name: "dependency unavailable", lookupErr: context.DeadlineExceeded, want: http.StatusServiceUnavailable},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := NewHandler(authService, nil, &fakeRecipientResolver{lookupErr: tc.lookupErr})
			req := httptest.NewRequest(http.MethodPost, "/v1/recipients/lookup", strings.NewReader(`{"identifier":"123456789012","currency":"YER"}`))
			req.Header.Set("Authorization", "Bearer "+login.Token)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, req)
			if response.Code != tc.want {
				t.Fatalf("expected %d, got %d: %s", tc.want, response.Code, response.Body.String())
			}
		})
	}
}
