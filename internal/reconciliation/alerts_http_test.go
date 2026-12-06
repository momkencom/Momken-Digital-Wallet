package reconciliation

import (
	"net/http"
	"net/http/httptest"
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
