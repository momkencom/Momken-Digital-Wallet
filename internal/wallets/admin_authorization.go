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

func AuthorizeAdminPermission(w http.ResponseWriter, r *http.Request, authService *auth.Service, checker AdminPermissionChecker, permission, unavailableMessage string) (auth.User, bool) {
	if authService == nil {
		writeWalletJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		writeWalletJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	user, err := authService.Authenticate(r.Context(), parts[1])
	if err != nil {
		writeWalletJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	if checker == nil {
		writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": unavailableMessage})
		return auth.User{}, false
	}
	allowed, err := checker.HasAdminPermission(r.Context(), user.Role, permission)
	if err != nil {
		writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "authorization service unavailable"})
		return auth.User{}, false
	}
	if !allowed {
		writeWalletJSON(w, http.StatusForbidden, map[string]string{"error": "permission denied"})
		return auth.User{}, false
	}
	return user, true
}

func authorizeAdminPermission(w http.ResponseWriter, r *http.Request, authService *auth.Service, checker AdminPermissionChecker, permission, unavailableMessage string) bool {
	_, ok := AuthorizeAdminPermission(w, r, authService, checker, permission, unavailableMessage)
	return ok
}
