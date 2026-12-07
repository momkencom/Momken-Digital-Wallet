package wallets

import (
	"context"
	"net/http"
	"strings"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

// AdminPermissionChecker resolves a role's effective permission from the database.
// Callers must fail closed on lookup errors; role names alone never grant access.
type AdminPermissionChecker interface {
	HasAdminPermission(context.Context, string, string) (bool, error)
}

func authorizeAdminPermission(w http.ResponseWriter, r *http.Request, authService *auth.Service, checker AdminPermissionChecker, permission, unavailableMessage string) bool {
	if authService == nil || checker == nil {
		writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": unavailableMessage})
		return false
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		writeWalletJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return false
	}
	user, err := authService.Authenticate(r.Context(), parts[1])
	if err != nil {
		writeWalletJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return false
	}
	allowed, err := checker.HasAdminPermission(r.Context(), user.Role, permission)
	if err != nil {
		writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "authorization service unavailable"})
		return false
	}
	if !allowed {
		writeWalletJSON(w, http.StatusForbidden, map[string]string{"error": "permission denied"})
		return false
	}
	return true
}
