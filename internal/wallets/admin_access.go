package wallets

import (
	"context"
	"net/http"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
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
	return mux
}

func (h *AdminAccessHandler) authorize(w http.ResponseWriter, r *http.Request, permission string) bool {
	_, ok := AuthorizeAdminPermission(w, r, h.auth, h.store, permission, "access catalog unavailable")
	return ok
}

func (h *AdminAccessHandler) roles(w http.ResponseWriter, r *http.Request) {
	if !h.authorize(w, r, "admin.roles.read") {
		return
	}
	roles, err := h.store.ListAdminRoles(r.Context())
	if err != nil {
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "access catalog could not be loaded"})
		return
	}
	if roles == nil {
		roles = []AdminRole{}
	}
	writeWalletJSON(w, http.StatusOK, map[string]any{"roles": roles})
}

func (h *AdminAccessHandler) permissions(w http.ResponseWriter, r *http.Request) {
	if !h.authorize(w, r, "admin.permissions.read") {
		return
	}
	permissions, err := h.store.ListAdminPermissions(r.Context())
	if err != nil {
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "access catalog could not be loaded"})
		return
	}
	if permissions == nil {
		permissions = []AdminPermission{}
	}
	writeWalletJSON(w, http.StatusOK, map[string]any{"permissions": permissions})
}
