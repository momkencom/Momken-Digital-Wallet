package syntheticfunding

import (
	"context"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type authMemory struct {
	user    auth.User
	session auth.Session
	role    string
}

func (s *authMemory) CreateUserWithSession(_ context.Context, u auth.User, ss auth.Session) (auth.User, error) {
	u.Role = s.role
	s.user = u
	s.session = ss
	return u, nil
}
func (s *authMemory) UserByEmail(context.Context, string) (auth.User, error) { return s.user, nil }
func (s *authMemory) UserByID(context.Context, string) (auth.User, error)    { return s.user, nil }
func (s *authMemory) CreateSessionWithAudit(_ context.Context, ss auth.Session, _, _ string) error {
	s.session = ss
	return nil
}
func (s *authMemory) SessionByTokenHash(context.Context, string) (auth.Session, error) {
	return s.session, nil
}
func (s *authMemory) RevokeSessionWithAudit(context.Context, string, string) error { return nil }
func authToken(t *testing.T, role string) (*auth.Service, string) {
	t.Helper()
	store := &authMemory{role: role}
	svc := auth.NewService(store, nil)
	result, err := svc.Register(context.Background(), role+"@example.test", "long-enough-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store.user.Role = role
	store.session.ExpiresAt = time.Now().Add(time.Hour)
	return svc, result.Token
}
func TestFundingEndpointRequiresAdministrator(t *testing.T) {
	authSvc, token := authToken(t, "customer")
	s, _, _ := setup()
	handler := NewHandlerWithAuthorization(authSvc, s, syntheticAdminPermission{})
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/synthetic-fundings", strings.NewReader(`{"wallet_id":"wallet-1","currency":"YER","amount":"250"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", "fund-001")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", rec.Code, rec.Body.String())
	}
}
func TestFundingEndpointRequiresAuthentication(t *testing.T) {
	authSvc, _ := authToken(t, "admin")
	s, _, _ := setup()
	handler := NewHandlerWithAuthorization(authSvc, s, syntheticAdminPermission{})
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/synthetic-fundings", strings.NewReader(`{"wallet_id":"wallet-1","currency":"YER","amount":"250"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
}
func TestFundingEndpointAllowsAdminAndReturnsNoInternalBalanceIDs(t *testing.T) {
	authSvc, token := authToken(t, "admin")
	s, _, _ := setup()
	handler := NewHandlerWithAuthorization(authSvc, s, syntheticAdminPermission{})
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/synthetic-fundings", strings.NewReader(`{"wallet_id":"wallet-1","currency":"YER","amount":"250"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", "fund-001")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "source-yer") || strings.Contains(rec.Body.String(), "customer-1") {
		t.Fatal("response leaked internal Blnk balance IDs")
	}
}

type syntheticAdminPermission struct{}

func (syntheticAdminPermission) HasAdminPermission(_ context.Context, role, permission string) (bool, error) {
	return role == "admin" && permission == "admin.funding.execute", nil
}

type denySyntheticPermission struct{}

func (denySyntheticPermission) HasAdminPermission(context.Context, string, string) (bool, error) {
	return false, nil
}
func TestSyntheticFundingRequiresExplicitExecutePermission(t *testing.T) {
	service, token := authToken(t, "admin")
	fundingService, _, _ := setup()
	handler := NewHandlerWithAuthorization(service, fundingService, denySyntheticPermission{})
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/synthetic-fundings", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("admin without execute grant must be denied, got %d: %s", res.Code, res.Body.String())
	}
}

func TestDisabledFundingServiceStillRequiresAdminAuthentication(t *testing.T) {
	a, token := authToken(t, "admin")
	h := NewHandlerWithAuthorization(a, nil, syntheticAdminPermission{})
	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, httptest.NewRequest(http.MethodPost, "/v1/admin/synthetic-fundings", strings.NewReader("{}")))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("disabled funding endpoint must authenticate before returning unavailable, got %d", unauth.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/synthetic-fundings", strings.NewReader("{}"))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("authorized request with disabled funding service must return 503, got %d", res.Code)
	}
}
