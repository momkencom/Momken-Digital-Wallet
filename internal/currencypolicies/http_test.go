package currencypolicies

import (
	"context"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type policyPermissionChecker struct{}

func (policyPermissionChecker) HasAdminPermission(_ context.Context, role, permission string) (bool, error) {
	return role == "admin", nil
}

type authStore struct {
	user    auth.User
	session auth.Session
}

func (s *authStore) CreateUserWithSession(_ context.Context, u auth.User, ss auth.Session) (auth.User, error) {
	s.user = u
	s.session = ss
	return u, nil
}
func (s *authStore) UserByEmail(context.Context, string) (auth.User, error) { return s.user, nil }
func (s *authStore) UserByID(context.Context, string) (auth.User, error)    { return s.user, nil }
func (s *authStore) CreateSessionWithAudit(_ context.Context, ss auth.Session, _, _ string) error {
	s.session = ss
	return nil
}
func (s *authStore) SessionByTokenHash(context.Context, string) (auth.Session, error) {
	return s.session, nil
}
func (s *authStore) RevokeSessionWithAudit(context.Context, string, string) error { return nil }
func tokenFor(t *testing.T, role string) (*auth.Service, string) {
	t.Helper()
	st := &authStore{}
	a := auth.NewService(st, nil)
	r, err := a.Register(context.Background(), role+"@example.test", "long-enough-password-123")
	if err != nil {
		t.Fatal(err)
	}
	st.user.Role = role
	st.session.ExpiresAt = time.Now().Add(time.Hour)
	return a, r.Token
}
func TestPolicyAPIRejectsCustomerAndUnauthenticatedUsers(t *testing.T) {
	for _, tc := range []struct {
		role, token string
		want        int
	}{{"customer", "", http.StatusUnauthorized}} {
		a, _ := tokenFor(t, "admin")
		h := NewHandlerWithAuthorization(a, NewService(&memoryStore{}, nil), policyPermissionChecker{})
		req := httptest.NewRequest(http.MethodGet, "/v1/admin/currency-policies", nil)
		req.Header.Set("Authorization", "Bearer "+tc.token)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		if rr.Code != tc.want {
			t.Fatalf("expected %d, got %d", tc.want, rr.Code)
		}
	}
	a, token := tokenFor(t, "customer")
	h := NewHandlerWithAuthorization(a, NewService(&memoryStore{}, nil), policyPermissionChecker{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/currency-policies", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", rr.Code)
	}
}
func TestPolicyAPIAdminCanCreateDraftButCannotApproveOwnDraft(t *testing.T) {
	a, token := tokenFor(t, "admin")
	s := NewService(&memoryStore{}, nil)
	h := NewHandlerWithAuthorization(a, s, policyPermissionChecker{})
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/currency-policies", strings.NewReader(`{"currency":"YER","precision":2,"min_amount":"1","max_amount":"9999","rounding_mode":"reject"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rr.Code, rr.Body.String())
	}
	req = httptest.NewRequest(http.MethodPost, "/v1/admin/currency-policies/YER/2/approve", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rr = httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("expected self-approval 403, got %d: %s", rr.Code, rr.Body.String())
	}
}
func TestPolicyAPIRejectsMalformedDraftBody(t *testing.T) {
	a, token := tokenFor(t, "admin")
	h := NewHandlerWithAuthorization(a, NewService(&memoryStore{}, nil), policyPermissionChecker{})
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/currency-policies", strings.NewReader(`{"currency":"YER","precision":2,"min_amount":"1","max_amount":"9999","rounding_mode":"reject","approved":true}`))
	req.Header.Set("Authorization", "Bearer "+token)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rr.Code)
	}
}

type denyPolicyPermission struct{}

func (denyPolicyPermission) HasAdminPermission(context.Context, string, string) (bool, error) {
	return false, nil
}
func TestCurrencyPolicyAPIRequiresExplicitPermissionForAdministrator(t *testing.T) {
	a, token := tokenFor(t, "admin")
	h := NewHandlerWithAuthorization(a, NewService(&memoryStore{}, nil), denyPolicyPermission{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/currency-policies", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("administrator without read grant must be denied, got %d: %s", res.Code, res.Body.String())
	}
}
