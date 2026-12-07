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
	items                                           []AdminStaff
	limit                                           int
	err                                             error
	grants                                          map[string]bool
	actorID, targetID, newRole, reason, correlation string
	roleChanges                                     int
	roleErr                                         error
	permissionErr                                   error
}

func (s *adminStaffStoreFake) HasAdminPermission(_ context.Context, role, permission string) (bool, error) {
	if s.permissionErr != nil {
		return false, s.permissionErr
	}
	if s.grants != nil {
		return s.grants[role+":"+permission], nil
	}
	return role == "admin", nil
}
func (s *adminStaffStoreFake) SetAdminStaffRole(_ context.Context, actorID, targetID, role, reason, correlation string) (bool, error) {
	s.roleChanges++
	s.actorID = actorID
	s.targetID = targetID
	s.newRole = role
	s.reason = reason
	s.correlation = correlation
	return s.roleErr == nil, s.roleErr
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

func TestAdminStaffRoleChangeRequiresExplicitUserManagementPermission(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminStaffStoreFake{grants: map[string]bool{}}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodPatch, "/v1/admin/staff/usr_target/role", strings.NewReader("{\"role\":\"operations\",\"reason\":\"role_change\"}"))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden || store.roleChanges != 0 {
		t.Fatalf("missing admin.users.manage must deny mutation: %d %s", res.Code, res.Body.String())
	}
}

func TestAdminStaffRoleChangeUsesAuthenticatedActorAndAuditableReason(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminStaffStoreFake{grants: map[string]bool{"admin:admin.users.manage": true}}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodPatch, "/v1/admin/staff/usr_target/role", strings.NewReader("{\"role\":\"operations\",\"reason\":\"staff_onboarding\"}"))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Request-ID", "staff-change-123")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || store.roleChanges != 1 || store.actorID == "" || store.targetID != "usr_target" || store.newRole != "operations" || store.reason != "staff_onboarding" || store.correlation != "staff-change-123" {
		t.Fatalf("unexpected role change result: %d %s %+v", res.Code, res.Body.String(), store)
	}
}

func TestAdminStaffRoleChangeRejectsCustomerAndInvalidBodies(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminStaffStoreFake{grants: map[string]bool{"admin:admin.users.manage": true}}
	h := NewAdminStaffHandler(service, store)
	for _, body := range []string{"{\"role\":\"customer\",\"reason\":\"role_change\"}", "{\"role\":\"operations\"}", "{\"role\":\"admin\",\"reason\":\"role_change\",\"actor_id\":\"forged\"}"} {
		req := httptest.NewRequest(http.MethodPatch, "/v1/admin/staff/usr_target/role", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != http.StatusBadRequest {
			t.Fatalf("body %s: expected 400, got %d %s", body, res.Code, res.Body.String())
		}
	}
	if store.roleChanges != 0 {
		t.Fatalf("invalid requests must not reach store: %d", store.roleChanges)
	}
}

func TestAdminStaffRoleChangeRequiresRoleManagementForAdminElevation(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminStaffStoreFake{grants: map[string]bool{"admin:admin.users.manage": true}}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodPatch, "/v1/admin/staff/usr_target/role", strings.NewReader("{\"role\":\"admin\",\"reason\":\"staff_onboarding\"}"))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden || store.roleChanges != 0 {
		t.Fatalf("admin elevation must require admin.roles.manage too: %d %s", res.Code, res.Body.String())
	}
}

func TestAdminStaffRoleChangeFailsClosedWhenElevationPermissionLookupFails(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminStaffStoreFake{grants: map[string]bool{"admin:admin.users.manage": true}, permissionErr: context.DeadlineExceeded}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodPatch, "/v1/admin/staff/usr_target/role", strings.NewReader("{\"role\":\"admin\",\"reason\":\"staff_onboarding\"}"))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusServiceUnavailable || store.roleChanges != 0 {
		t.Fatalf("permission lookup failure must fail closed: %d %s", res.Code, res.Body.String())
	}
}

func TestAdminStaffRoleChangeMapsSelfAndLastAdministratorGuards(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	for _, tc := range []struct {
		name  string
		cause error
	}{
		{"self role change", ErrAdminStaffSelfChange},
		{"last active administrator", ErrAdminLastAdministrator},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &adminStaffStoreFake{grants: map[string]bool{"admin:admin.users.manage": true}, roleErr: tc.cause}
			h := NewAdminStaffHandler(service, store)
			req := httptest.NewRequest(http.MethodPatch, "/v1/admin/staff/usr_target/role", strings.NewReader("{\"role\":\"operations\",\"reason\":\"role_change\"}"))
			req.Header.Set("Authorization", "Bearer "+token)
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)
			if res.Code != http.StatusConflict {
				t.Fatalf("expected conflict for %s, got %d %s", tc.name, res.Code, res.Body.String())
			}
		})
	}
}

func TestAdminStaffRoleChangeDropsUnsafeCorrelationMetadata(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminStaffStoreFake{grants: map[string]bool{"admin:admin.users.manage": true}}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodPatch, "/v1/admin/staff/usr_target/role", strings.NewReader("{\"role\":\"operations\",\"reason\":\"role_change\"}"))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Request-ID", "email@example.test")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || store.correlation != "" {
		t.Fatalf("unsafe request ID must be omitted: %d %q %s", res.Code, store.correlation, res.Body.String())
	}
}

func TestAdminStaffRoleChangeMapsRevokedPermissionToForbidden(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminStaffStoreFake{grants: map[string]bool{"admin:admin.users.manage": true}, roleErr: ErrAdminStaffPermissionDenied}
	h := NewAdminStaffHandler(service, store)
	req := httptest.NewRequest(http.MethodPatch, "/v1/admin/staff/usr_target/role", strings.NewReader("{\"role\":\"operations\",\"reason\":\"role_change\"}"))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("revoked staff-management authority must be denied: %d %s", res.Code, res.Body.String())
	}
}
