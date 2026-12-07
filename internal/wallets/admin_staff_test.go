package wallets

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type adminStaffStoreFake struct {
	items []AdminStaff
	limit int
	err   error
}

func (s *adminStaffStoreFake) HasAdminPermission(_ context.Context, role, permission string) (bool, error) {
	return role == "admin", nil
}

func (s *adminStaffStoreFake) ListAdminStaff(_ context.Context, limit int) ([]AdminStaff, error) {
	s.limit = limit
	return s.items, s.err
}

func TestAdminStaffListRequiresAdministrator(t *testing.T) {
	service, token := adminWalletAuth(t, "customer")
	h := NewAdminStaffHandler(service, &adminStaffStoreFake{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/staff", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", res.Code, res.Body.String())
	}
}

func TestAdminStaffListReturnsOnlyNonCustomerSafeSummaries(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	created := time.Date(2026, 12, 7, 1, 0, 0, 0, time.UTC)
	store := &adminStaffStoreFake{items: []AdminStaff{{ID: "usr_admin", Email: "admin@example.test", Role: "admin", Status: "active", CreatedAt: created}}}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/staff?limit=20", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", res.Code, res.Body.String())
	}
	var body struct {
		Staff []AdminStaff `json:"staff"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Staff) != 1 || body.Staff[0].Role != "admin" || store.limit != 20 {
		t.Fatalf("unexpected response: %+v limit=%d", body, store.limit)
	}
	for _, forbidden := range []string{"password_hash", "permission", "token", "secret"} {
		if strings.Contains(res.Body.String(), forbidden) {
			t.Fatalf("sensitive field %q leaked: %s", forbidden, res.Body.String())
		}
	}
}

func TestAdminStaffListRejectsUnknownQuery(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	h := NewAdminStaffHandler(service, &adminStaffStoreFake{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/staff?role=admin", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", res.Code, res.Body.String())
	}
}

func TestAdminStaffListRejectsInvalidLimitBeforeStoreAccess(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminStaffStoreFake{}
	h := NewAdminStaffHandler(service, store)
	for _, query := range []string{"?limit=0", "?limit=101", "?limit=abc", "?limit=10&limit=20", "?role=admin"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/admin/staff"+query, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != http.StatusBadRequest {
			t.Fatalf("query %q: expected 400, got %d: %s", query, res.Code, res.Body.String())
		}
	}
	if store.limit != 0 {
		t.Fatalf("store must not be called for invalid query, got limit %d", store.limit)
	}
}

func TestAdminStaffListUsesDefaultLimitAndReturnsEmptyArray(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminStaffStoreFake{}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/staff", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || store.limit != 50 || !strings.Contains(res.Body.String(), `"staff":[]`) {
		t.Fatalf("unexpected response: status=%d limit=%d body=%s", res.Code, store.limit, res.Body.String())
	}
}

func TestAdminStaffListHidesStoreErrors(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminStaffStoreFake{err: context.DeadlineExceeded}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/staff", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusInternalServerError || strings.Contains(res.Body.String(), "context deadline") {
		t.Fatalf("store error was not safely handled: %d %s", res.Code, res.Body.String())
	}
}
