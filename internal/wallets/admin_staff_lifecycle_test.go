package wallets

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type staffLifecycleFake struct {
	adminStaffStoreFake
	email, role, hash, actor   string
	statusID, status, reason   string
	acceptedHash, passwordHash string
}

func (s *staffLifecycleFake) CreateAdminStaffInvitation(_ context.Context, actor, email, role, hash string, _ time.Time) error {
	s.actor, s.email, s.role, s.hash = actor, email, role, hash
	return nil
}
func (s *staffLifecycleFake) AcceptAdminStaffInvitation(_ context.Context, hash, passwordHash, userID string) (string, error) {
	s.acceptedHash, s.passwordHash = hash, passwordHash
	return "usr_created", nil
}
func (s *staffLifecycleFake) SetAdminStaffStatus(_ context.Context, actor, target, status, reason, _ string) (bool, error) {
	s.actor, s.statusID, s.status, s.reason = actor, target, status, reason
	return true, nil
}

func TestStaffInvitationRequiresExplicitPermissionAndStoresOnlyTokenHash(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &staffLifecycleFake{adminStaffStoreFake: adminStaffStoreFake{grants: map[string]bool{"admin:admin.users.manage": true}}}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/staff/invitations", strings.NewReader(`{"email":"New.Staff@example.test","role":"operations"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusCreated || store.email != "new.staff@example.test" || store.role != "operations" || len(store.hash) != 64 || strings.Contains(res.Body.String(), store.hash) {
		t.Fatalf("unexpected invitation response: %d %s", res.Code, res.Body.String())
	}
}
func TestStaffAdminInvitationRequiresRoleManagementPermission(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &staffLifecycleFake{adminStaffStoreFake: adminStaffStoreFake{grants: map[string]bool{"admin:admin.users.manage": true}}}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/staff/invitations", strings.NewReader(`{"email":"new@example.test","role":"admin"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden || store.email != "" {
		t.Fatalf("admin elevation not denied: %d %s", res.Code, res.Body.String())
	}
}
func TestStaffStatusRequiresReasonAndUsesAuthenticatedActor(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &staffLifecycleFake{adminStaffStoreFake: adminStaffStoreFake{grants: map[string]bool{"admin:admin.users.manage": true}}}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodPatch, "/v1/admin/staff/usr_target/status", strings.NewReader(`{"status":"suspended","reason":"staff_offboarding"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || store.statusID != "usr_target" || store.status != "suspended" || store.actor == "" || store.reason != "staff_offboarding" {
		t.Fatalf("unexpected status change: %d %s", res.Code, res.Body.String())
	}
}
func TestInvitationAcceptanceRejectsWeakPasswordBeforeStore(t *testing.T) {
	service, _ := adminWalletAuth(t, "admin")
	store := &staffLifecycleFake{}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/accept-invitation", strings.NewReader(`{"token":"01234567890123456789012345678901","password":"short"}`))
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest || store.acceptedHash != "" {
		t.Fatalf("weak password accepted: %d %s", res.Code, res.Body.String())
	}
}
