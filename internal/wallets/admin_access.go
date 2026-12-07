package wallets

import (
	"context"
	"net/http"
	"strings"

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

func (h *AdminAccessHandler) authorize(w http.ResponseWriter, r *http.Request) bool {
	if h.auth == nil || h.store == nil {
		writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "access catalog unavailable"})
		return false
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		writeWalletJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return false
	}
	user, err := h.auth.Authenticate(r.Context(), parts[1])
	if err != nil {
		writeWalletJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return false
	}
	if user.Role != "admin" {
		writeWalletJSON(w, http.StatusForbidden, map[string]string{"error": "administrator role required"})
		return false
	}
	return true
}

func (h *AdminAccessHandler) roles(w http.ResponseWriter, r *http.Request) {
	if !h.authorize(w, r) {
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
	if !h.authorize(w, r) {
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
