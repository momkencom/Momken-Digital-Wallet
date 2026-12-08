package statements

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

func TestStatementHandlerRequiresAuthentication(t *testing.T) {
	h := NewHandler(auth.NewService(nil, nil), nil)
	r := httptest.NewRequest(http.MethodGet, "/v1/wallets/w1/statement", nil)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}
func TestStatementHandlerRejectsInvalidPagination(t *testing.T) {
	store := &fakeStore{balanceID: "b1", currency: "YER"}
	svc := NewService(store, &fakeLedger{balance: &Balance{Amount: "0", Precision: 2, Currency: "YER"}})
	authStore := &statementAuthStore{}
	a := auth.NewService(authStore, nil)
	login, err := a.Register(context.Background(), "stmt@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(a, svc)
	for _, path := range []string{"/v1/wallets/w1/statement?limit=0", "/v1/wallets/w1/statement?limit=101", "/v1/wallets/w1/statement?offset=-1", "/v1/wallets/w1/statement?from=2026-12-07T00:00:00Z&to=2026-12-06T00:00:00Z"} {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Header.Set("Authorization", "Bearer "+login.Token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s expected 400 got %d %s", path, w.Code, w.Body.String())
		}
	}
}

type statementAuthStore struct {
	user    auth.User
	session auth.Session
}

func (s *statementAuthStore) CreateUserWithSession(_ context.Context, u auth.User, ss auth.Session) (auth.User, error) {
	if u.Role == "customer" {
		verifiedAt := time.Now().UTC()
		u.PhoneE164 = "+967777454765"
		u.PhoneVerifiedAt = &verifiedAt
	}
	s.user = u
	s.session = ss
	return u, nil
}
func (s *statementAuthStore) UserByEmail(context.Context, string) (auth.User, error) {
	return s.user, nil
}
func (s *statementAuthStore) UserByID(context.Context, string) (auth.User, error) { return s.user, nil }
func (s *statementAuthStore) CreateSessionWithAudit(_ context.Context, ss auth.Session, _, _ string) error {
	s.session = ss
	return nil
}
func (s *statementAuthStore) SessionByTokenHash(context.Context, string) (auth.Session, error) {
	return s.session, nil
}
func (s *statementAuthStore) SessionByRefreshTokenHash(context.Context, string) (auth.Session, error) {
	return s.session, nil
}
func (s *statementAuthStore) RotateSessionWithAudit(_ context.Context, _ string, next auth.Session, _ string) error {
	s.session = next
	return nil
}
func (s *statementAuthStore) RevokeSessionWithAudit(context.Context, string, string) error {
	return nil
}

func TestStatementHandlerReturnsOwnedWalletStatementWithoutLedgerIdentifiers(t *testing.T) {
	authDB := &statementAuthStore{}
	a := auth.NewService(authDB, nil)
	login, err := a.Register(context.Background(), "statement-owner@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{balanceID: "private-blnk-balance", currency: "SAR", entries: []Entry{{ID: "tr_public", Direction: "debit", Amount: "12500", Precision: 2, Currency: "SAR", Status: "applied", CounterpartyName: "Recipient Name", CounterpartyAccountNumberMasked: "••••••••9012"}}}
	service := NewService(store, &fakeLedger{balance: &Balance{Amount: "7500", Precision: 2, Currency: "SAR"}})
	handler := NewHandler(a, service)
	req := httptest.NewRequest(http.MethodGet, "/v1/wallets/wallet-owner/statement?limit=10&offset=0", nil)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body.String())
	}
	if store.actor != login.User.ID || store.wallet != "wallet-owner" {
		t.Fatalf("statement was not scoped to authenticated owner: %+v", store)
	}
	if strings.Contains(response.Body.String(), "private-blnk-balance") || strings.Contains(response.Body.String(), "blnk_balance_id") || strings.Contains(response.Body.String(), "123456789012") {
		t.Fatal("response leaked internal ledger identifiers or full counterparty account number")
	}
	if !strings.Contains(response.Body.String(), "Recipient Name") || !strings.Contains(response.Body.String(), "••••••••9012") {
		t.Fatalf("statement should include counterparty confirmation details: %s", response.Body.String())
	}
}

func TestStatementHandlerExportsCSVWithBalanceSnapshotAndMovements(t *testing.T) {
	authDB := &statementAuthStore{}
	a := auth.NewService(authDB, nil)
	login, err := a.Register(context.Background(), "statement-csv@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{balanceID: "internal", currency: "USD", entries: []Entry{{ID: "tr_csv", Direction: "credit", Amount: "250", Precision: 2, Currency: "USD", Status: "applied", CounterpartyName: "Sender Name", CounterpartyAccountNumberMasked: "••••••••9012"}}}
	handler := NewHandler(a, NewService(store, &fakeLedger{balance: &Balance{Amount: "250", Precision: 2, Currency: "USD"}}))
	req := httptest.NewRequest(http.MethodGet, "/v1/wallets/wallet-csv/statement?format=csv", nil)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK || !strings.Contains(response.Header().Get("Content-Type"), "text/csv") || !strings.Contains(response.Body.String(), "balance_snapshot") || !strings.Contains(response.Body.String(), "tr_csv") || !strings.Contains(response.Body.String(), "counterparty_display_name") || !strings.Contains(response.Body.String(), "Sender Name") {
		t.Fatalf("unexpected CSV response: %d %s %s", response.Code, response.Header().Get("Content-Type"), response.Body.String())
	}
}

func TestAdminStatementHandlerRequiresAdministratorRole(t *testing.T) {
	authDB := &statementAuthStore{}
	service := auth.NewService(authDB, nil)
	login, err := service.Register(context.Background(), "statement-customer@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewAdminHandlerWithAuthorization(service, nil, statementAdminPermissionChecker{})
	request := httptest.NewRequest(http.MethodGet, "/v1/admin/wallets/wallet-1/statement", nil)
	request.Header.Set("Authorization", "Bearer "+login.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("non-admin must receive 403, got %d: %s", response.Code, response.Body.String())
	}
}

func TestAdminStatementHandlerFailsClosedWhenLedgerIntegrationIsUnavailable(t *testing.T) {
	authDB := &statementAuthStore{}
	service := auth.NewService(authDB, nil)
	login, err := service.Register(context.Background(), "statement-admin@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	authDB.user.Role = "admin"
	handler := NewAdminHandlerWithAuthorization(service, nil, statementAdminPermissionChecker{})
	request := httptest.NewRequest(http.MethodGet, "/v1/admin/wallets/wallet-1/statement", nil)
	request.Header.Set("Authorization", "Bearer "+login.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("admin statement without ledger must return 503, got %d: %s", response.Code, response.Body.String())
	}
}

type statementAdminPermissionChecker struct{}

func (statementAdminPermissionChecker) HasAdminPermission(_ context.Context, role, permission string) (bool, error) {
	return role == "admin", nil
}

type denyStatementPermission struct{}

func (denyStatementPermission) HasAdminPermission(context.Context, string, string) (bool, error) {
	return false, nil
}
func TestAdminStatementRequiresExplicitWalletReadPermission(t *testing.T) {
	authDB := &statementAuthStore{}
	service := auth.NewService(authDB, nil)
	login, err := service.Register(context.Background(), "statement-denied@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	authDB.user.Role = "admin"
	handler := NewAdminHandlerWithAuthorization(service, nil, denyStatementPermission{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/wallets/wallet-1/statement", nil)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("admin without wallet read permission must be denied, got %d: %s", res.Code, res.Body.String())
	}
}

func TestCustomerBalancesEndpointReturnsOnlyOwnedPostedBalanceSnapshots(t *testing.T) {
	authDB := &statementAuthStore{}
	a := auth.NewService(authDB, nil)
	login, err := a.Register(context.Background(), "wallet-balances@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{wallets: []WalletReference{{ID: "wallet-yer", Currency: "YER", BalanceID: "private-blnk-yer"}, {ID: "wallet-sar", Currency: "SAR", BalanceID: "private-blnk-sar"}}}
	ledger := &multiBalanceLedger{balances: map[string]*Balance{"private-blnk-yer": {Amount: "100250", Precision: 2, Currency: "YER"}, "private-blnk-sar": {Amount: "750", Precision: 2, Currency: "SAR"}}}
	handler := NewHandler(a, NewService(store, ledger))
	req := httptest.NewRequest(http.MethodGet, "/v1/wallets/balances", nil)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body.String())
	}
	for _, expected := range []string{"wallet-yer", "wallet-sar", "100250", "750", "blnk_posted_balance"} {
		if !strings.Contains(response.Body.String(), expected) {
			t.Fatalf("response missing %q: %s", expected, response.Body.String())
		}
	}
	for _, secret := range []string{"private-blnk-yer", "private-blnk-sar", "balance_id"} {
		if strings.Contains(response.Body.String(), secret) {
			t.Fatalf("response leaked internal field %q: %s", secret, response.Body.String())
		}
	}
	if store.actor != login.User.ID {
		t.Fatalf("wallet lookup was not scoped to authenticated user: %q", store.actor)
	}
}

func TestCustomerBalancesEndpointRequiresCustomerRole(t *testing.T) {
	authDB := &statementAuthStore{}
	a := auth.NewService(authDB, nil)
	login, err := a.Register(context.Background(), "staff-wallet-balances@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	authDB.user.Role = "operations"
	handler := NewHandler(a, NewService(&fakeStore{}, &multiBalanceLedger{}))
	req := httptest.NewRequest(http.MethodGet, "/v1/wallets/balances", nil)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusForbidden {
		t.Fatalf("non-customer should receive 403, got %d", response.Code)
	}
}

func TestCustomerBalancesEndpointRejectsUnexpectedQueryParameters(t *testing.T) {
	authDB := &statementAuthStore{}
	a := auth.NewService(authDB, nil)
	login, err := a.Register(context.Background(), "wallet-balances-query@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(a, NewService(&fakeStore{}, &multiBalanceLedger{}))
	req := httptest.NewRequest(http.MethodGet, "/v1/wallets/balances?with_queued=true", nil)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("unexpected query must receive 400, got %d", response.Code)
	}
}

func TestCustomerStatementAndBalancesRemainRegisteredWithoutLedgerIntegration(t *testing.T) {
	authDB := &statementAuthStore{}
	a := auth.NewService(authDB, nil)
	login, err := a.Register(context.Background(), "statement-disabled@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(a, nil)
	for _, target := range []string{"/v1/wallets/wallet-disabled/statement", "/v1/wallets/balances"} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", "Bearer "+login.Token)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s should return 503 when read-only ledger integration is disabled, got %d: %s", target, response.Code, response.Body.String())
		}
	}
}

func TestStatementRejectsUnknownAndRepeatedQueryParameters(t *testing.T) {
	authDB := &statementAuthStore{}
	a := auth.NewService(authDB, nil)
	login, err := a.Register(context.Background(), "statement-strict-query@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(a, NewService(&fakeStore{balanceID: "b1", currency: "YER"}, &fakeLedger{balance: &Balance{Amount: "0", Precision: 2, Currency: "YER"}}))
	for _, target := range []string{
		"/v1/wallets/w1/statement?limit=10&owner_id=other",
		"/v1/wallets/w1/statement?limit=10&limit=20",
		"/v1/wallets/w1/statement?format=csv&format=json",
		"/v1/wallets/w1/statement?from=2026-12-01T00:00:00Z&from=2026-12-02T00:00:00Z",
		"/v1/wallets/w1/statement?format=xlsx",
	} {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", "Bearer "+login.Token)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusBadRequest {
			t.Fatalf("%s: expected 400, got %d %s", target, res.Code, res.Body.String())
		}
	}
}

func TestStatementCSVNeutralizesSpreadsheetFormulaCells(t *testing.T) {
	authDB := &statementAuthStore{}
	a := auth.NewService(authDB, nil)
	login, err := a.Register(context.Background(), "statement-csv-injection@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{balanceID: "b1", currency: "YER", entries: []Entry{{
		ID: "tr_safe", Direction: "debit", Amount: "100", Precision: 2, Currency: "YER",
		Description: "=HYPERLINK(\"https://evil.example\")", CounterpartyName: "@SUM(1+1)",
		CounterpartyAccountNumberMasked: "••••••••1234", Status: "applied",
	}}}
	handler := NewHandler(a, NewService(store, &fakeLedger{balance: &Balance{Amount: "0", Precision: 2, Currency: "YER"}}))
	req := httptest.NewRequest(http.MethodGet, "/v1/wallets/w1/statement?format=csv", nil)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	body := res.Body.String()
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", res.Code, body)
	}
	if strings.Contains(body, `,"=HYPERLINK`) || strings.Contains(body, ",@SUM") {
		t.Fatalf("CSV formula payload was not neutralized: %s", body)
	}
	if !strings.Contains(body, `,"'=HYPERLINK`) || !strings.Contains(body, ",'@SUM") {
		t.Fatalf("CSV text cells should be prefixed with apostrophe: %s", body)
	}
}

func TestCustomerStatementEndpointRequiresCustomerRole(t *testing.T) {
	authDB := &statementAuthStore{}
	a := auth.NewService(authDB, nil)
	login, err := a.Register(context.Background(), "staff-statement@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	authDB.user.Role = "operations"
	handler := NewHandler(a, NewService(&fakeStore{balanceID: "b1", currency: "YER"}, &fakeLedger{balance: &Balance{Amount: "0", Precision: 2, Currency: "YER"}}))
	req := httptest.NewRequest(http.MethodGet, "/v1/wallets/w1/statement", nil)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("non-customer statement access must be denied, got %d: %s", res.Code, res.Body.String())
	}
}
