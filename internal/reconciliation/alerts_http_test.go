package reconciliation

import (
	"context"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAlertEndpointsRequireAdministratorAuthentication(t *testing.T) {
	handler := NewHandlerWithAlerts(nil, nil, nil, nil, nil)
	for _, path := range []string{"/v1/admin/reconciliation/alerts", "/v1/admin/reconciliation/alerts/policies", "/v1/admin/reconciliation/alerts/alert-1/acknowledge"} {
		method := http.MethodGet
		if path[len(path)-len("acknowledge"):] == "acknowledge" {
			method = http.MethodPost
		}
		req := httptest.NewRequest(method, path, nil)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s: expected 401, got %d", method, path, res.Code)
		}
	}
}

func TestNotificationOperationsEndpointsRequireAdministratorAuthentication(t *testing.T) {
	h := NewHandlerWithNotifications(nil, nil, nil, nil, nil, nil)
	paths := []struct{ method, path string }{
		{http.MethodGet, "/v1/admin/reconciliation/notifications/deliveries/stats"},
		{http.MethodGet, "/v1/admin/reconciliation/notifications/deliveries/delivery-1/attempts"},
		{http.MethodPost, "/v1/admin/reconciliation/notifications/deliveries/delivery-1/retry"},
	}
	for _, p := range paths {
		req := httptest.NewRequest(p.method, p.path, nil)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s: expected 401, got %d", p.method, p.path, res.Code)
		}
	}
}

func TestNotificationStoreRejectsInvalidAttemptQueries(t *testing.T) {
	store := NewPostgresNotificationStore(nil)
	if _, err := store.ListAttempts(nil, "", 10); err == nil {
		t.Fatal("expected empty delivery id to be rejected")
	}
	if _, err := store.ListAttempts(nil, "delivery-1", 101); err == nil {
		t.Fatal("expected oversized attempt limit to be rejected")
	}
	if _, err := store.DeliveryStats(nil); err == nil {
		t.Fatal("expected nil database pool to be rejected")
	}
	if err := store.RetryDelivery(nil, "delivery-1", "admin-1"); err == nil {
		t.Fatal("expected nil database pool to be rejected")
	}
}

type reconciliationAuthStore struct {
	user    auth.User
	session auth.Session
}

func (s *reconciliationAuthStore) CreateUserWithSession(_ context.Context, u auth.User, session auth.Session) (auth.User, error) {
	s.user = u
	s.session = session
	return u, nil
}
func (s *reconciliationAuthStore) UserByEmail(context.Context, string) (auth.User, error) {
	return s.user, nil
}
func (s *reconciliationAuthStore) UserByID(context.Context, string) (auth.User, error) {
	return s.user, nil
}
func (s *reconciliationAuthStore) CreateSessionWithAudit(_ context.Context, session auth.Session, _, _ string) error {
	s.session = session
	return nil
}
func (s *reconciliationAuthStore) SessionByTokenHash(context.Context, string) (auth.Session, error) {
	return s.session, nil
}
func (s *reconciliationAuthStore) RevokeSessionWithAudit(context.Context, string, string) error {
	return nil
}

type denyReconciliationPermission struct{}

func (denyReconciliationPermission) HasAdminPermission(context.Context, string, string) (bool, error) {
	return false, nil
}

func TestReconciliationReadAndManageRoutesRequireDistinctExplicitGrants(t *testing.T) {
	store := &reconciliationAuthStore{}
	authService := auth.NewService(store, nil)
	login, err := authService.Register(context.Background(), "reconciliation-admin@example.test", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store.user.Role = "admin"
	handler := NewHandlerWithNotificationsAndAuthorization(authService, nil, nil, nil, nil, nil, denyReconciliationPermission{})
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/v1/admin/reconciliation/alerts"},
		{http.MethodPost, "/v1/admin/reconciliation/alerts/alert-1/acknowledge"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+login.Token)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusForbidden {
			t.Fatalf("%s %s: missing permission must deny admin, got %d: %s", tc.method, tc.path, res.Code, res.Body.String())
		}
	}
}

type allowReconciliationPermission struct{}

func (allowReconciliationPermission) HasAdminPermission(context.Context, string, string) (bool, error) {
	return true, nil
}

func TestReconciliationServiceErrorsUseJSONAPIError(t *testing.T) {
	store := &reconciliationAuthStore{}
	a := auth.NewService(store, nil)
	login, err := a.Register(context.Background(), "reconciliation-json@example.test", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store.user.Role = "admin"
	h := NewHandlerWithNotificationsAndAuthorization(a, nil, nil, nil, nil, nil, allowReconciliationPermission{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/reconciliation/preview", nil)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", res.Code)
	}
	if !strings.Contains(res.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("503 must use application/json, got %q", res.Header().Get("Content-Type"))
	}
	if !strings.Contains(res.Body.String(), `"error"`) {
		t.Fatalf("503 must return APIError JSON, got %q", res.Body.String())
	}
}
