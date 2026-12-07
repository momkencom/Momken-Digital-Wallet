package wallets

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

var (
	ErrAdminRoleNotFound            = errors.New("admin role not found")
	ErrAdminPermissionNotFound      = errors.New("admin permission not found")
	ErrAdminRolePermissionProtected = errors.New("protected role permission")
	ErrAdminAccessActorUnavailable  = errors.New("admin access actor unavailable")
	ErrAdminRolePermissionDenied    = errors.New("admin role permission denied")
)

type AdminRole struct {
	Key            string   `json:"key"`
	Description    string   `json:"description"`
	PermissionKeys []string `json:"permission_keys"`
}
type AdminPermission struct {
	Key         string `json:"key"`
	Resource    string `json:"resource"`
	Action      string `json:"action"`
	Description string `json:"description"`
}
type AdminAccessStore interface {
	AdminPermissionChecker
	ListAdminRoles(context.Context) ([]AdminRole, error)
	ListAdminPermissions(context.Context) ([]AdminPermission, error)
	SetAdminRolePermission(context.Context, string, string, string, bool, string, string) (bool, error)
}
type AdminAccessHandler struct {
	auth  *auth.Service
	store AdminAccessStore
}

func NewAdminAccessHandler(authService *auth.Service, store AdminAccessStore) http.Handler {
	h := &AdminAccessHandler{auth: authService, store: store}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/roles", h.roles)
	mux.HandleFunc("GET /v1/admin/permissions", h.permissions)
	mux.HandleFunc("POST /v1/admin/roles/{role}/permissions", h.setRolePermission)
	return mux
}
func (h *AdminAccessHandler) authorize(w http.ResponseWriter, r *http.Request, p string) (auth.User, bool) {
	return AuthorizeAdminPermission(w, r, h.auth, h.store, p, "access catalog unavailable")
}
func (h *AdminAccessHandler) roles(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorize(w, r, "admin.roles.read"); !ok {
		return
	}
	roles, err := h.store.ListAdminRoles(r.Context())
	if err != nil {
		writeWalletJSON(w, 500, map[string]string{"error": "access catalog could not be loaded"})
		return
	}
	if roles == nil {
		roles = []AdminRole{}
	}
	writeWalletJSON(w, 200, map[string]any{"roles": roles})
}
func (h *AdminAccessHandler) permissions(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorize(w, r, "admin.permissions.read"); !ok {
		return
	}
	permissions, err := h.store.ListAdminPermissions(r.Context())
	if err != nil {
		writeWalletJSON(w, 500, map[string]string{"error": "access catalog could not be loaded"})
		return
	}
	if permissions == nil {
		permissions = []AdminPermission{}
	}
	writeWalletJSON(w, 200, map[string]any{"permissions": permissions})
}
func (h *AdminAccessHandler) setRolePermission(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.authorize(w, r, "admin.roles.manage")
	if !ok {
		return
	}
	role := strings.TrimSpace(r.PathValue("role"))
	if role == "" || len(role) > 64 {
		writeWalletJSON(w, 400, map[string]string{"error": "invalid role"})
		return
	}
	var in struct {
		PermissionKey string `json:"permission_key"`
		Granted       *bool  `json:"granted"`
		Reason        string `json:"reason"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeWalletJSON(w, 400, map[string]string{"error": "invalid request body"})
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeWalletJSON(w, 400, map[string]string{"error": "invalid request body"})
		return
	}
	in.PermissionKey = strings.TrimSpace(in.PermissionKey)
	in.Reason = strings.TrimSpace(in.Reason)
	validReasons := map[string]bool{"role_change": true, "access_review": true, "staff_onboarding": true, "staff_offboarding": true, "security_incident": true}
	if in.PermissionKey == "" || len(in.PermissionKey) > 128 || in.Granted == nil || !validReasons[in.Reason] {
		writeWalletJSON(w, 400, map[string]string{"error": "permission_key, granted and a valid reason code are required"})
		return
	}
	correlation := strings.TrimSpace(r.Header.Get("X-Request-ID"))
	if len(correlation) > 128 {
		correlation = ""
	}
	for _, char := range correlation {
		if !((char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || strings.ContainsRune("._:-", char)) {
			correlation = ""
			break
		}
	}
	changed, err := h.store.SetAdminRolePermission(r.Context(), actor.ID, role, in.PermissionKey, *in.Granted, in.Reason, correlation)
	switch {
	case errors.Is(err, ErrAdminRoleNotFound):
		writeWalletJSON(w, 404, map[string]string{"error": "role not found"})
	case errors.Is(err, ErrAdminPermissionNotFound):
		writeWalletJSON(w, 404, map[string]string{"error": "permission not found"})
	case errors.Is(err, ErrAdminRolePermissionProtected):
		writeWalletJSON(w, 409, map[string]string{"error": "this permission is protected to prevent administrator lockout"})
	case errors.Is(err, ErrAdminAccessActorUnavailable), errors.Is(err, ErrAdminRolePermissionDenied):
		writeWalletJSON(w, http.StatusForbidden, map[string]string{"error": "role management permission is no longer available"})
	case err != nil:
		writeWalletJSON(w, 500, map[string]string{"error": "role permission could not be updated"})
	default:
		writeWalletJSON(w, 200, map[string]any{"role": role, "permission_key": in.PermissionKey, "granted": *in.Granted, "changed": changed})
	}
}
