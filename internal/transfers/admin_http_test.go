package transfers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type adminTransferAuthStore struct {
	users    map[string]auth.User
	sessions map[string]auth.Session
}

func newAdminTransferAuthStore() *adminTransferAuthStore {
	return &adminTransferAuthStore{users: map[string]auth.User{}, sessions: map[string]auth.Session{}}
}
func (s *adminTransferAuthStore) CreateUserWithSession(_ context.Context, u auth.User, v auth.Session) (auth.User, error) {
	s.users[u.ID] = u
	s.sessions[v.TokenHash] = v
	return u, nil
}
func (s *adminTransferAuthStore) UserByEmail(_ context.Context, email string) (auth.User, error) {
	for _, u := range s.users {
		if u.Email == email {
			return u, nil
		}
	}
	return auth.User{}, auth.ErrInvalidCredentials
}
func (s *adminTransferAuthStore) UserByID(_ context.Context, id string) (auth.User, error) {
	u, ok := s.users[id]
	if !ok {
		return auth.User{}, auth.ErrInvalidCredentials
	}
	return u, nil
}
func (s *adminTransferAuthStore) CreateSessionWithAudit(_ context.Context, v auth.Session, _, _ string) error {
	s.sessions[v.TokenHash] = v
	return nil
}
func (s *adminTransferAuthStore) SessionByTokenHash(_ context.Context, hash string) (auth.Session, error) {
	v, ok := s.sessions[hash]
	if !ok {
		return auth.Session{}, auth.ErrUnauthenticated
	}
	return v, nil
}
func (s *adminTransferAuthStore) RevokeSessionWithAudit(_ context.Context, hash, _ string) error {
	delete(s.sessions, hash)
	return nil
}

type adminTransferListFake struct {
	rows  []AdminTransfer
	limit int
	err   error
}

func (s *adminTransferListFake) HasAdminPermission(_ context.Context, role, permission string) (bool, error) {
	return role == "admin", nil
}
func (s *adminTransferListFake) ListAdminTransfers(_ context.Context, limit int) ([]AdminTransfer, error) {
	s.limit = limit
	return s.rows, s.err
}
func adminTransferAuth(t *testing.T, role string) (*auth.Service, string) {
	t.Helper()
	store := newAdminTransferAuthStore()
	svc := auth.NewService(store, nil)
	result, err := svc.Register(context.Background(), role+"@example.test", "long-enough-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store.users[result.User.ID] = auth.User{ID: result.User.ID, Email: result.User.Email, Role: role, Status: "active"}
	return svc, result.Token
}

func TestAdminTransferListRequiresAuthentication(t *testing.T) {
	svc, _ := adminTransferAuth(t, "admin")
	h := NewAdminTransferHandler(svc, &adminTransferListFake{})
	r := httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/v1/admin/transfers", nil))
	if r.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d: %s", r.Code, r.Body.String())
	}
}
func TestAdminTransferListRejectsNonAdmin(t *testing.T) {
	svc, token := adminTransferAuth(t, "customer")
	h := NewAdminTransferHandler(svc, &adminTransferListFake{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/transfers", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	r := httptest.NewRecorder()
	h.ServeHTTP(r, req)
	if r.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d: %s", r.Code, r.Body.String())
	}
}
func TestAdminTransferListReturnsBoundedReadOnlyRows(t *testing.T) {
	svc, token := adminTransferAuth(t, "admin")
	created := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	store := &adminTransferListFake{rows: []AdminTransfer{{ID: "tr_1", ActorID: "usr_1", Reference: "ref_1", SourceWalletID: "wlt_1", DestinationWalletID: "wlt_2", Amount: "500", Precision: 2, Currency: "YER", Status: StatusApplied, CreatedAt: created}}}
	h := NewAdminTransferHandler(svc, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/transfers?limit=20", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	r := httptest.NewRecorder()
	h.ServeHTTP(r, req)
	if r.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", r.Code, r.Body.String())
	}
	var body struct {
		Transfers []AdminTransfer `json:"transfers"`
	}
	if err := json.Unmarshal(r.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Transfers) != 1 || body.Transfers[0].ID != "tr_1" || store.limit != 20 {
		t.Fatalf("unexpected admin transfer result: %+v limit=%d", body, store.limit)
	}
}
func TestAdminTransferListRejectsInvalidLimit(t *testing.T) {
	svc, token := adminTransferAuth(t, "admin")
	h := NewAdminTransferHandler(svc, &adminTransferListFake{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/transfers?limit=1000", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	r := httptest.NewRecorder()
	h.ServeHTTP(r, req)
	if r.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", r.Code, r.Body.String())
	}
}

type denyTransferPermission struct{}

func (denyTransferPermission) HasAdminPermission(context.Context, string, string) (bool, error) {
	return false, nil
}
func TestAdminTransferListRequiresExplicitPermissionEvenForAdminRole(t *testing.T) {
	svc, token := adminTransferAuth(t, "admin")
	handler := NewAdminTransferHandlerWithAuthorization(svc, &adminTransferListFake{}, denyTransferPermission{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/transfers", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("admin without explicit transfer permission must be denied, got %d: %s", res.Code, res.Body.String())
	}
}
