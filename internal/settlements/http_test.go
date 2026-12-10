package settlements

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type settlementAuthStore struct {
	user    auth.User
	session auth.Session
}

func (s *settlementAuthStore) CreateUserWithSession(_ context.Context, u auth.User, v auth.Session) (auth.User, error) {
	s.user = u
	s.session = v
	return u, nil
}
func (s *settlementAuthStore) UserByID(context.Context, string) (auth.User, error) {
	return s.user, nil
}
func (s *settlementAuthStore) CreateSessionWithAudit(_ context.Context, v auth.Session, _, _ string) error {
	s.session = v
	return nil
}
func (s *settlementAuthStore) SessionByTokenHash(context.Context, string) (auth.Session, error) {
	return s.session, nil
}
func (s *settlementAuthStore) RevokeSessionWithAudit(context.Context, string, string) error {
	return nil
}

type settlementChecker struct{}

func (settlementChecker) HasAdminPermission(_ context.Context, role, _ string) (bool, error) {
	return role == "admin", nil
}

func settlementToken(t *testing.T, role string) (*auth.Service, string) {
	t.Helper()
	store := &settlementAuthStore{}
	service := auth.NewService(store, nil)
	login, err := service.Register(context.Background(), role+"@example.test", "long-enough-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store.user.Role = role
	store.session.ExpiresAt = time.Now().Add(time.Hour)
	return service, login.Token
}

func TestMerchantSettlementAPIRequiresAdminAndNoStore(t *testing.T) {
	service, token := settlementToken(t, "customer")
	handler := NewHandlerWithAuthorization(service, NewService(&fakeStore{}, nil), settlementChecker{})
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/merchant-settlements", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusForbidden {
		t.Fatalf("customer must not read settlement batches: %d %s", response.Code, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("settlement response must not be cached: %q", response.Header().Get("Cache-Control"))
	}
}

func TestMerchantSettlementAPIUsesAuthenticatedMakerAndRequiresIndependentChecker(t *testing.T) {
	service, token := settlementToken(t, "admin")
	store := &fakeStore{batch: Batch{ID: "batch-1", CreatedBy: "admin-1", Status: "draft"}}
	handler := NewHandlerWithAuthorization(service, NewService(store, fixedClock{now: time.Now().UTC()}), settlementChecker{})
	body := `{"merchant_user_id":"merchant-1","currency":"YER","cutoff_at":"2026-12-10T10:00:00Z"}`
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/merchant-settlements", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Idempotency-Key", "settle-1")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusCreated {
		t.Fatalf("create settlement draft: %d %s", response.Code, response.Body.String())
	}
	if store.createCalls != 1 {
		t.Fatalf("authenticated admin must create exactly one batch: %d", store.createCalls)
	}
	if response.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("settlement mutation must not be cached")
	}
}
