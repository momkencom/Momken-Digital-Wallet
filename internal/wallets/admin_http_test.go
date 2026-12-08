package wallets

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type adminWalletListStoreFake struct {
	rows  []AdminWallet
	limit int
	err   error
}

func (s *adminWalletListStoreFake) HasAdminPermission(_ context.Context, role, permission string) (bool, error) {
	return role == "admin", nil
}

func (s *adminWalletListStoreFake) ListAdminWallets(_ context.Context, limit int) ([]AdminWallet, error) {
	s.limit = limit
	return s.rows, s.err
}

func adminWalletAuth(t *testing.T, role string) (*auth.Service, string) {
	t.Helper()
	store := newWalletAuthMemoryStore()
	service := auth.NewService(store, nil)
	result, err := service.Register(context.Background(), role+"@example.test", "long-enough-password-123")
	if err != nil {
		t.Fatal(err)
	}
	user := auth.User{ID: result.User.ID, Email: result.User.Email, Role: role, Status: "active"}
	if role == "customer" || role == "merchant" {
		verifiedAt := time.Now().UTC()
		user.PhoneE164 = "+967777454765"
		user.PhoneVerifiedAt = &verifiedAt
	}
	store.users[result.User.ID] = user
	return service, result.Token
}

func TestAdminWalletListRequiresAuthentication(t *testing.T) {
	authService, _ := adminWalletAuth(t, "admin")
	h := NewAdminWalletHandler(authService, &adminWalletListStoreFake{})
	r := httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/v1/admin/wallets", nil))
	if r.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", r.Code, r.Body.String())
	}
}

func TestAdminWalletListRejectsNonAdmin(t *testing.T) {
	authService, token := adminWalletAuth(t, "customer")
	h := NewAdminWalletHandler(authService, &adminWalletListStoreFake{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/wallets", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	r := httptest.NewRecorder()
	h.ServeHTTP(r, req)
	if r.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", r.Code, r.Body.String())
	}
}

func TestAdminWalletListReturnsBoundedReadOnlyRecords(t *testing.T) {
	authService, token := adminWalletAuth(t, "admin")
	created := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	store := &adminWalletListStoreFake{rows: []AdminWallet{{ID: "wlt_1", OwnerUserID: "usr_1", Currency: "YER", Status: "active", ProvisioningState: "ready", CreatedAt: created, UpdatedAt: created}}}
	h := NewAdminWalletHandler(authService, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/wallets?limit=25", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	r := httptest.NewRecorder()
	h.ServeHTTP(r, req)
	if r.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", r.Code, r.Body.String())
	}
	var body struct {
		Wallets []AdminWallet `json:"wallets"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Wallets) != 1 || body.Wallets[0].ID != "wlt_1" || store.limit != 25 {
		t.Fatalf("unexpected admin wallet response: %+v limit=%d", body, store.limit)
	}
}

func TestAdminWalletListRejectsInvalidLimit(t *testing.T) {
	authService, token := adminWalletAuth(t, "admin")
	h := NewAdminWalletHandler(authService, &adminWalletListStoreFake{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/wallets?limit=1000", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	r := httptest.NewRecorder()
	h.ServeHTTP(r, req)
	if r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", r.Code, r.Body.String())
	}
}
