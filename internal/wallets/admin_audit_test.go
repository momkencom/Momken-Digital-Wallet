package wallets

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type adminAuditStoreFake struct {
	rows  []AdminAuditEvent
	limit int
	err   error
}

func (s *adminAuditStoreFake) HasAdminPermission(_ context.Context, role, permission string) (bool, error) {
	return role == "admin", nil
}

func (s *adminAuditStoreFake) ListAdminAuditEvents(_ context.Context, limit int) ([]AdminAuditEvent, error) {
	s.limit = limit
	return s.rows, s.err
}
func TestAdminAuditRequiresAdministrator(t *testing.T) {
	service, token := adminWalletAuth(t, "customer")
	h := NewAdminAuditHandler(service, &adminAuditStoreFake{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/audit-events", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", res.Code, res.Body.String())
	}
}
func TestAdminAuditReturnsBoundedEvents(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	at := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	store := &adminAuditStoreFake{rows: []AdminAuditEvent{{ID: 7, ActorUserID: "usr_1", ActorEmail: "admin@example.test", Action: "wallet.balance.ready", TargetType: "wallet", TargetID: "wlt_1", OccurredAt: at}}}
	h := NewAdminAuditHandler(service, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/audit-events?limit=25", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", res.Code, res.Body.String())
	}
	var body struct {
		Events []AdminAuditEvent `json:"events"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Events) != 1 || body.Events[0].ID != 7 || store.limit != 25 {
		t.Fatalf("unexpected response: %+v limit=%d", body, store.limit)
	}
}
func TestAdminAuditRejectsInvalidLimit(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	h := NewAdminAuditHandler(service, &adminAuditStoreFake{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/audit-events?limit=1000", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", res.Code, res.Body.String())
	}
}
