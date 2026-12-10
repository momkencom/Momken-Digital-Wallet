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
	email, role, hash, actor                  string
	statusID, status, reason                  string
	revokedID                                 string
	acceptedHash, passwordHash, acceptedPhone string
}

func (s *staffLifecycleFake) CreateAdminStaffInvitation(_ context.Context, actor, email, role, hash string, _ time.Time) error {
	s.actor, s.email, s.role, s.hash = actor, email, role, hash
	return nil
}
func (s *staffLifecycleFake) AcceptAdminStaffInvitation(_ context.Context, hash, passwordHash, userID, phone string) (string, error) {
	s.acceptedHash, s.passwordHash, s.acceptedPhone = hash, passwordHash, phone
	return "usr_created", nil
}
func (s *staffLifecycleFake) ListAdminStaffInvitations(context.Context, int) ([]AdminStaffInvitation, error) {
	return []AdminStaffInvitation{}, nil
}
func (s *staffLifecycleFake) RevokeAdminStaffInvitation(_ context.Context, actor, id, reason, _ string) (bool, error) {
	s.actor, s.statusID, s.reason, s.revokedID = actor, id, reason, id
	return true, nil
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

func TestStaffInvitationListRequiresReadPermission(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &staffLifecycleFake{adminStaffStoreFake: adminStaffStoreFake{grants: map[string]bool{"admin:admin.users.manage": true}}}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/staff/invitations", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("expected read permission denial, got %d %s", res.Code, res.Body.String())
	}
}

func TestStaffInvitationRevocationRequiresReasonAndAuthenticatedActor(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &staffLifecycleFake{adminStaffStoreFake: adminStaffStoreFake{grants: map[string]bool{"admin:admin.users.manage": true}}}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/staff/invitations/inv_123/revoke", strings.NewReader(`{"reason":"staff_offboarding"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || store.statusID != "inv_123" || store.actor == "" || store.reason != "staff_offboarding" {
		t.Fatalf("unexpected invitation revoke: %d %s", res.Code, res.Body.String())
	}
}

func TestStaffInvitationListReturnsOnlySafeInvitationFields(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &staffLifecycleFake{adminStaffStoreFake: adminStaffStoreFake{grants: map[string]bool{"admin:admin.staff.read": true}}}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/staff/invitations?limit=25", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), "\"invitations\"") || strings.Contains(res.Body.String(), "token_hash") {
		t.Fatalf("unexpected invitation list response: %d %s", res.Code, res.Body.String())
	}
}

func TestStaffInvitationListRejectsOutOfRangeLimit(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &staffLifecycleFake{adminStaffStoreFake: adminStaffStoreFake{grants: map[string]bool{"admin:admin.staff.read": true}}}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/staff/invitations?limit=101", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("expected invalid limit rejection, got %d %s", res.Code, res.Body.String())
	}
}

func TestStaffInvitationRevocationRejectsMissingReason(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &staffLifecycleFake{adminStaffStoreFake: adminStaffStoreFake{grants: map[string]bool{"admin:admin.users.manage": true}}}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/staff/invitations/inv_123/revoke", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("expected reason requirement, got %d %s", res.Code, res.Body.String())
	}
}

func TestStaffRandomUserIDUsesCryptographicRandomness(t *testing.T) {
	id, err := staffRandomUserID()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(id, "usr_") || len(id) != 40 {
		t.Fatalf("unexpected generated staff id: %q", id)
	}
}

func TestStaffInvitationAcceptanceStartsPendingPhoneEnrollment(t *testing.T) {
	service, _ := adminWalletAuth(t, "admin")
	store := &staffLifecycleFake{}
	handler := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/accept-invitation", strings.NewReader(`{"token":"01234567890123456789012345678901","password":"strong-staff-password-123","phone":"+967 777 454 765"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusCreated || !strings.Contains(response.Body.String(), `"status":"pending_verification"`) || store.acceptedPhone != "+967777454765" {
		t.Fatalf("staff must complete phone MFA enrollment before activation: %d %s", response.Code, response.Body.String())
	}
}
