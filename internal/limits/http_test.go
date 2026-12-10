package limits

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type limitHTTPAuthStore struct {
	user    auth.User
	session auth.Session
}

func (s *limitHTTPAuthStore) CreateUserWithSession(_ context.Context, u auth.User, v auth.Session) (auth.User, error) {
	s.user = u
	s.session = v
	return u, nil
}
func (s *limitHTTPAuthStore) UserByID(context.Context, string) (auth.User, error) { return s.user, nil }
func (s *limitHTTPAuthStore) CreateSessionWithAudit(_ context.Context, v auth.Session, _, _ string) error {
	s.session = v
	return nil
}
func (s *limitHTTPAuthStore) SessionByTokenHash(context.Context, string) (auth.Session, error) {
	return s.session, nil
}
func (s *limitHTTPAuthStore) RevokeSessionWithAudit(context.Context, string, string) error {
	return nil
}

type limitHTTPChecker struct{}

func (limitHTTPChecker) HasAdminPermission(_ context.Context, role, _ string) (bool, error) {
	return role == "admin", nil
}
func limitHTTPToken(t *testing.T, role string) (*auth.Service, string) {
	t.Helper()
	store := &limitHTTPAuthStore{}
	service := auth.NewService(store, nil)
	login, err := service.Register(context.Background(), role+"@example.test", "long-enough-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store.user.Role = role
	store.session.ExpiresAt = time.Now().Add(time.Hour)
	return service, login.Token
}
func TestTransactionLimitAPIRequiresAdminAndDisablesCaching(t *testing.T) {
	service, token := limitHTTPToken(t, "customer")
	handler := NewHandlerWithAuthorization(service, NewService(&fakeStore{}, nil), limitHTTPChecker{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/transaction-limit-policies", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusForbidden {
		t.Fatalf("customer must not read limit policies: %d %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("policy response must not be cached: %q", response.Header().Get("Cache-Control"))
	}
}
func TestTransactionLimitAPIRequiresMakerCheckerApproval(t *testing.T) {
	service, token := limitHTTPToken(t, "admin")
	store := &fakeStore{}
	handler := NewHandlerWithAuthorization(service, NewService(store, nil), limitHTTPChecker{})
	body := `{"currency":"YER","actor_role":"customer","operation_type":"wallet_transfer","enabled":true,"max_transaction_amount":"5000","daily_amount_limit":"10000","daily_transaction_limit":5,"monthly_amount_limit":"50000","monthly_transaction_limit":20}`
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/transaction-limit-policies", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusCreated {
		t.Fatalf("create policy draft: %d %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("policy mutation must not be cached")
	}
	approve := httptest.NewRequest(http.MethodPost, "/v1/admin/transaction-limit-policies/YER/customer/wallet_transfer/1/approve", nil)
	approve.Header.Set("Authorization", "Bearer "+token)
	approved := httptest.NewRecorder()
	handler.ServeHTTP(approved, approve)
	if approved.Code != http.StatusForbidden {
		t.Fatalf("policy maker cannot approve own draft: %d %s", approved.Code, approved.Body.String())
	}
}
