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

type adminCustomersStoreFake struct {
	items                []AdminCustomer
	detail               AdminCustomerDetail
	listLimit            int
	listErr, errorDetail error
}

func (s *adminCustomersStoreFake) HasAdminPermission(_ context.Context, role, permission string) (bool, error) {
	return role == "admin", nil
}

func (s *adminCustomersStoreFake) ListAdminCustomers(_ context.Context, limit int) ([]AdminCustomer, error) {
	s.listLimit = limit
	return s.items, s.listErr
}
func (s *adminCustomersStoreFake) GetAdminCustomer(_ context.Context, id string) (AdminCustomerDetail, error) {
	if id != s.detail.ID {
		return AdminCustomerDetail{}, ErrAdminCustomerNotFound
	}
	return s.detail, s.errorDetail
}
func TestAdminCustomerListRequiresAdministrator(t *testing.T) {
	service, token := adminWalletAuth(t, "customer")
	h := NewAdminCustomersHandler(service, &adminCustomersStoreFake{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/customers", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", res.Code, res.Body.String())
	}
}
func TestAdminCustomerListReturnsOnlyCustomerSummaries(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	created := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	store := &adminCustomersStoreFake{items: []AdminCustomer{{ID: "usr_1", Email: "customer@example.test", Role: "customer", Status: "active", AccountNumber: "123456789012", WalletCount: 2, CreatedAt: created}}}
	h := NewAdminCustomersHandler(service, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/customers?limit=25", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", res.Code, res.Body.String())
	}
	var body struct {
		Customers []AdminCustomer `json:"customers"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Customers) != 1 || body.Customers[0].ID != "usr_1" || store.listLimit != 25 {
		t.Fatalf("unexpected customer list: %+v", body)
	}
}
func TestAdminCustomerDetailReturnsWalletSummariesWithoutLedgerIdentifiers(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminCustomersStoreFake{detail: AdminCustomerDetail{AdminCustomer: AdminCustomer{ID: "usr_1", Email: "customer@example.test", Role: "customer", Status: "active"}, Wallets: []AdminWallet{{ID: "wlt_1", Currency: "YER", Status: "active", ProvisioningState: "ready"}}}}
	h := NewAdminCustomersHandler(service, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/customers/usr_1", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", res.Code, res.Body.String())
	}
	if strings.Contains(res.Body.String(), "blnk_balance_id") {
		t.Fatalf("response leaked ledger identifier: %s", res.Body.String())
	}
}
func TestAdminCustomerDetailNotFound(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	h := NewAdminCustomersHandler(service, &adminCustomersStoreFake{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/customers/missing", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusNotFound {
		t.Fatalf("expected 404, got %d: %s", res.Code, res.Body.String())
	}
}
func TestAdminCustomerListRejectsInvalidLimit(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	h := NewAdminCustomersHandler(service, &adminCustomersStoreFake{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/customers?limit=999", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", res.Code, res.Body.String())
	}
}
