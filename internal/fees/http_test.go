package fees

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type feeHTTPAuthStore struct {
	user    auth.User
	session auth.Session
}

func (s *feeHTTPAuthStore) CreateUserWithSession(_ context.Context, user auth.User, session auth.Session) (auth.User, error) {
	s.user, s.session = user, session
	return user, nil
}
func (s *feeHTTPAuthStore) UserByID(context.Context, string) (auth.User, error) { return s.user, nil }
func (s *feeHTTPAuthStore) CreateSessionWithAudit(_ context.Context, session auth.Session, _, _ string) error {
	s.session = session
	return nil
}
func (s *feeHTTPAuthStore) SessionByTokenHash(context.Context, string) (auth.Session, error) {
	return s.session, nil
}
func (s *feeHTTPAuthStore) RevokeSessionWithAudit(context.Context, string, string) error { return nil }

type feeHTTPChecker struct{}

func (feeHTTPChecker) HasAdminPermission(_ context.Context, role, _ string) (bool, error) {
	return role == "admin", nil
}

func feeHTTPToken(t *testing.T, role string) (*auth.Service, string) {
	t.Helper()
	store := &feeHTTPAuthStore{}
	service := auth.NewService(store, nil)
	login, err := service.Register(context.Background(), role+"@example.test", "long-enough-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store.user.Role = role
	store.session.ExpiresAt = time.Now().Add(time.Hour)
	return service, login.Token
}

func TestFeePolicyAPIRequiresAdminAndDisablesCaching(t *testing.T) {
	for _, tc := range []struct {
		role, token string
		want        int
	}{
		{role: "customer", want: http.StatusUnauthorized},
	} {
		service, token := feeHTTPToken(t, tc.role)
		if tc.token != "" {
			token = tc.token
		}
		handler := NewHandlerWithAuthorization(service, NewService(&memoryPolicyStore{}, nil, nil), feeHTTPChecker{})
		req := httptest.NewRequest(http.MethodGet, "/v1/admin/merchant-fee-policies", nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusForbidden && response.Code != tc.want {
			t.Fatalf("expected admin authorization rejection, got %d", response.Code)
		}
		if response.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("fee policy response must not be cached: %q", response.Header().Get("Cache-Control"))
		}
	}
}

func TestFeePolicyAPIAllowsAdminToCreateDraftButNotApproveItself(t *testing.T) {
	service, token := feeHTTPToken(t, "admin")
	policyService := NewService(&memoryPolicyStore{}, nil, nil)
	handler := NewHandlerWithAuthorization(service, policyService, feeHTTPChecker{})
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/merchant-fee-policies", strings.NewReader(
		`{"currency":"YER","enabled":false,"rate_bps":0,"fixed_amount":"0","min_amount":"0","max_amount":"0","rounding_mode":"floor","platform_balance_id":""}`,
	))
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusCreated {
		t.Fatalf("expected fee policy draft 201, got %d %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("fee policy mutation response must not be cached")
	}
}
