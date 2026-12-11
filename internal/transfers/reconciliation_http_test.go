package transfers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type reconciliationPermissionChecker struct{}

func (reconciliationPermissionChecker) HasAdminPermission(_ context.Context, role, _ string) (bool, error) {
	return role == "admin", nil
}

func TestReconciliationRoutesAuthenticateBeforeCheckingUnavailableService(t *testing.T) {
	store := &transferAuthStore{}
	a := auth.NewService(store, nil)
	login, err := a.Register(context.Background(), "reconciliation-admin@example.test", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store.user.Role = "admin"
	h := NewReconciliationHandlerWithAuthorization(a, nil, reconciliationPermissionChecker{})
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/v1/admin/transfers/reconciliation"},
		{http.MethodPost, "/v1/admin/transfers/reconciliation/reconcile-missing"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			unauth := httptest.NewRecorder()
			h.ServeHTTP(unauth, httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}")))
			if unauth.Code != http.StatusUnauthorized {
				t.Fatalf("missing bearer must return 401, got %d", unauth.Code)
			}
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader("{}"))
			req.Header.Set("Authorization", "Bearer "+login.Token)
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)
			if res.Code != http.StatusServiceUnavailable {
				t.Fatalf("authenticated request with disabled reconciliation service must return 503, got %d", res.Code)
			}
			if !strings.Contains(res.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("503 must be JSON APIError, got content type %q and body %q", res.Header().Get("Content-Type"), res.Body.String())
			}
		})
	}
}
