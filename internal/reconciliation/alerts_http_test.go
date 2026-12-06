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
