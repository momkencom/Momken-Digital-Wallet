package reconciliation

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNotificationAdminEndpointsRequireAuthentication(t *testing.T) {
	h := NewHandlerWithNotifications(nil, nil, nil, nil, nil, nil)
	paths := []struct{ method, path string }{
		{http.MethodGet, "/v1/admin/reconciliation/notifications/recipients"},
		{http.MethodPost, "/v1/admin/reconciliation/notifications/recipients"},
		{http.MethodPost, "/v1/admin/reconciliation/notifications/recipients/r1/disable"},
		{http.MethodPost, "/v1/admin/reconciliation/notifications/recipients/r1/enable"},
		{http.MethodGet, "/v1/admin/reconciliation/notifications/deliveries"},
	}
	for _, tc := range paths {
		req := httptest.NewRequest(tc.method, tc.path, nil)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: got %d want 401", tc.method, tc.path, res.Code)
		}
	}
}
