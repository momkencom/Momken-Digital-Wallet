package wallets

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type adminAccessStoreFake struct {
	roles         []AdminRole
	permissions   []AdminPermission
	err           error
	grants        map[string]bool
	permissionErr error
	mutations     int
	actorID       string
	role          string
	permission    string
	granted       bool
	reason        string
	correlation   string
	mutationErr   error
}

func (s *adminAccessStoreFake) HasAdminPermission(_ context.Context, role, permission string) (bool, error) {
	if s.permissionErr != nil {
		return false, s.permissionErr
	}
	if s.grants == nil {
		return role == "admin", nil
	}
	return s.grants[role+":"+permission], nil
}

func (s *adminAccessStoreFake) SetAdminRolePermission(_ context.Context, actorID, role, permission string, granted bool, reason, correlation string) (bool, error) {
	s.mutations++
	s.actorID = actorID
	s.role = role
	s.permission = permission
	s.granted = granted
	s.reason = reason
	s.correlation = correlation
	return s.mutationErr == nil, s.mutationErr
}
func (s *adminAccessStoreFake) ListAdminRoles(context.Context) ([]AdminRole, error) {
	return s.roles, s.err
}
func (s *adminAccessStoreFake) ListAdminPermissions(context.Context) ([]AdminPermission, error) {
	return s.permissions, s.err
}

func TestAdminAccessCatalogRequiresAdministrator(t *testing.T) {
	service, token := adminWalletAuth(t, "customer")
	h := NewAdminAccessHandler(service, &adminAccessStoreFake{})
	for _, path := range []string{"/v1/admin/roles", "/v1/admin/permissions"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403, got %d: %s", path, res.Code, res.Body.String())
		}
	}
}

func TestAdminAccessCatalogReturnsRoleGrantsAndPermissionDefinitions(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminAccessStoreFake{
		roles:       []AdminRole{{Key: "admin", Description: "Platform administrator", PermissionKeys: []string{"admin.staff.read", "admin.roles.manage"}}},
		permissions: []AdminPermission{{Key: "admin.staff.read", Resource: "staff", Action: "read", Description: "Read staff directory"}},
	}
	h := NewAdminAccessHandler(service, store)
	for _, tc := range []struct {
		path string
		key  string
	}{
		{path: "/v1/admin/roles", key: "roles"},
		{path: "/v1/admin/permissions", key: "permissions"},
	} {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d: %s", tc.path, res.Code, res.Body.String())
		}
		var body map[string]json.RawMessage
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if len(body[tc.key]) == 0 || string(body[tc.key]) == "null" {
			t.Fatalf("%s response missing %s: %s", tc.path, tc.key, res.Body.String())
		}
	}
}

func TestAdminAccessCatalogReturnsEmptyArraysAndHidesStoreErrors(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	for _, tc := range []struct {
		name   string
		store  *adminAccessStoreFake
		want   string
		status int
	}{
		{name: "empty", store: &adminAccessStoreFake{}, want: `"roles":[]`, status: http.StatusOK},
		{name: "error", store: &adminAccessStoreFake{err: context.DeadlineExceeded}, want: "access catalog could not be loaded", status: http.StatusInternalServerError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := NewAdminAccessHandler(service, tc.store)
			req := httptest.NewRequest(http.MethodGet, "/v1/admin/roles", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			res := httptest.NewRecorder()
			h.ServeHTTP(res, req)
			if res.Code != tc.status || (tc.want != "" && !strings.Contains(res.Body.String(), tc.want)) {
				t.Fatalf("unexpected response: %d %s", res.Code, res.Body.String())
			}
			if strings.Contains(res.Body.String(), "context deadline") {
				t.Fatalf("internal error leaked: %s", res.Body.String())
			}
		})
	}
}

func TestAdminAccessCatalogRequiresExplicitPermissionGrant(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminAccessStoreFake{grants: map[string]bool{}}
	h := NewAdminAccessHandler(service, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/roles", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("missing permission grant must deny access, got %d: %s", res.Code, res.Body.String())
	}
}

func TestAdminAccessCatalogFailsClosedWhenPermissionLookupFails(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminAccessStoreFake{permissionErr: context.DeadlineExceeded}
	h := NewAdminAccessHandler(service, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/roles", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusServiceUnavailable || strings.Contains(res.Body.String(), "context deadline") {
		t.Fatalf("permission lookup must fail closed without leaking internals, got %d: %s", res.Code, res.Body.String())
	}
}

func TestAdminRolePermissionMutationRequiresExplicitManageGrant(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminAccessStoreFake{grants: map[string]bool{}}
	h := NewAdminAccessHandler(service, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/roles/operations/permissions", strings.NewReader(`{"permission_key":"admin.staff.read","granted":true,"reason":"role_change"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden || store.mutations != 0 {
		t.Fatalf("ungranted administrator must not mutate roles: %d %s", res.Code, res.Body.String())
	}
}
func TestAdminRolePermissionMutationUsesAuthenticatedActorAndValidatedReason(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminAccessStoreFake{grants: map[string]bool{"admin:admin.roles.manage": true}}
	h := NewAdminAccessHandler(service, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/roles/operations/permissions", strings.NewReader(`{"permission_key":"admin.staff.read","granted":true,"reason":"access_review"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Request-ID", "req-safe-123")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", res.Code, res.Body.String())
	}
	if store.mutations != 1 || store.actorID == "" || store.role != "operations" || store.permission != "admin.staff.read" || !store.granted || store.reason != "access_review" || store.correlation != "req-safe-123" {
		t.Fatalf("mutation did not preserve authenticated audit context: %+v", store)
	}
}
func TestAdminRolePermissionMutationRejectsFreeformReasonAndUnknownFields(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	for _, body := range []string{`{"permission_key":"admin.staff.read","granted":true,"reason":"please grant me"}`, `{"permission_key":"admin.staff.read","granted":true,"reason":"role_change","actor_id":"forged"}`} {
		store := &adminAccessStoreFake{grants: map[string]bool{"admin:admin.roles.manage": true}}
		h := NewAdminAccessHandler(service, store)
		req := httptest.NewRequest(http.MethodPost, "/v1/admin/roles/operations/permissions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != http.StatusBadRequest || store.mutations != 0 {
			t.Fatalf("invalid body should be rejected: %d %s", res.Code, res.Body.String())
		}
	}
}

func TestAdminRolePermissionMutationDropsUnsafeCorrelationMetadata(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminAccessStoreFake{grants: map[string]bool{"admin:admin.roles.manage": true}}
	h := NewAdminAccessHandler(service, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/roles/operations/permissions", strings.NewReader(`{"permission_key":"admin.staff.read","granted":true,"reason":"access_review"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Request-ID", "person@example.test")
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || store.correlation != "" {
		t.Fatalf("unsafe correlation metadata must be omitted: %d %q %s", res.Code, store.correlation, res.Body.String())
	}
}

func TestAdminRolePermissionMutationRechecksAuthorityInsideStoreTransaction(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &adminAccessStoreFake{grants: map[string]bool{"admin:admin.roles.manage": true}, mutationErr: ErrAdminRolePermissionDenied}
	h := NewAdminAccessHandler(service, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/roles/operations/permissions", strings.NewReader("{\"permission_key\":\"admin.staff.read\",\"granted\":true,\"reason\":\"access_review\"}"))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("stale role-management authority must be denied: %d %s", res.Code, res.Body.String())
	}
}
