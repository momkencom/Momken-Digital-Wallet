package kyc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type httpAuthStore struct{ user auth.User }

func (s httpAuthStore) CreateUserWithSession(context.Context, auth.User, auth.Session) (auth.User, error) {
	return auth.User{}, nil
}
func (s httpAuthStore) UserByID(context.Context, string) (auth.User, error) { return s.user, nil }
func (s httpAuthStore) CreateSessionWithAudit(context.Context, auth.Session, string, string) error {
	return nil
}
func (s httpAuthStore) SessionByTokenHash(context.Context, string) (auth.Session, error) {
	return auth.Session{UserID: s.user.ID, ExpiresAt: time.Now().Add(time.Hour)}, nil
}
func (s httpAuthStore) RevokeSessionWithAudit(context.Context, string, string) error { return nil }

type httpPermissionChecker struct{ allowed bool }

func (c httpPermissionChecker) HasAdminPermission(context.Context, string, string) (bool, error) {
	return c.allowed, nil
}

func TestKYCSubmissionAPIRequiresSecretsAndNeverCaches(t *testing.T) {
	verified := time.Now().UTC()
	a := auth.NewService(httpAuthStore{user: auth.User{ID: "customer-1", Role: "customer", Status: "active", PhoneVerifiedAt: &verified}}, nil)
	h := NewHandler(a, NewService(&fakeStore{}, "", ""), httpPermissionChecker{})
	body := `{"legal_name":"Test Person","date_of_birth":"1990-01-01","document_type":"passport","issuing_country":"YE","document_number":"12345678","document_expiry_date":"2030-01-01T00:00:00Z","consent_version":"kyc-cdd-v1","consented":true}`
	r := httptest.NewRequest(http.MethodPost, "/v1/kyc/cases", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer valid-test-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing secrets must fail closed, got %d: %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("sensitive KYC response must not be cached: %v", w.Header())
	}
}

func TestKYCAdminEndpointsRequireDedicatedPermission(t *testing.T) {
	a := auth.NewService(httpAuthStore{user: auth.User{ID: "admin-1", Role: "admin", Status: "active"}}, nil)
	h := NewHandler(a, NewService(&fakeStore{}, strings.Repeat("e", 32), strings.Repeat("h", 32)), httpPermissionChecker{allowed: false})
	r := httptest.NewRequest(http.MethodGet, "/v1/admin/kyc/cases", nil)
	r.Header.Set("Authorization", "Bearer valid-test-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("KYC admin route must enforce explicit permission, got %d", w.Code)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("KYC admin response must not be cached")
	}
}
