package wallets

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type AdminWalletHandler struct {
	auth  *auth.Service
	store AdminWalletListStore
}

func NewAdminWalletHandler(authService *auth.Service, store AdminWalletListStore) http.Handler {
	h := &AdminWalletHandler{auth: authService, store: store}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/wallets", h.list)
	return mux
}

func (h *AdminWalletHandler) list(w http.ResponseWriter, r *http.Request) {
	if h.auth == nil || h.store == nil {
		writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "admin wallet listing unavailable"})
		return
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		writeWalletJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	user, err := h.auth.Authenticate(r.Context(), parts[1])
	if err != nil {
		writeWalletJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	if user.Role != "admin" {
		writeWalletJSON(w, http.StatusForbidden, map[string]string{"error": "administrator role required"})
		return
	}
	for key, values := range r.URL.Query() {
		if key != "limit" || len(values) != 1 {
			writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid query parameters"})
			return
		}
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed < 1 || parsed > 100 {
			writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be between 1 and 100"})
			return
		}
		limit = parsed
	}
	items, err := h.store.ListAdminWallets(r.Context(), limit)
	if err != nil {
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "wallets could not be loaded"})
		return
	}
	if items == nil {
		items = []AdminWallet{}
	}
	writeWalletJSON(w, http.StatusOK, map[string]any{"wallets": items})
}
