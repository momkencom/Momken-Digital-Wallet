package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAdminReconciliationReadRoutesAreRegisteredWithoutLedgerConfiguration(t *testing.T) {
	mux := http.NewServeMux()
	registerAdminReconciliationReadRoutes(mux, nil, nil)
	for _, path := range []string{
		"/v1/admin/reconciliation/runs",
		"/v1/admin/reconciliation/alerts",
		"/v1/admin/reconciliation/notifications/deliveries",
		"/v1/admin/reconciliation/notifications/deliveries/stats",
	} {
		recorder := httptest.NewRecorder()
		mux.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
		if recorder.Code != http.StatusUnauthorized {
			t.Errorf("GET %s should reach the protected handler and return 401, got %d", path, recorder.Code)
		}
	}
}
