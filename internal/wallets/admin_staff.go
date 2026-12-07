package wallets

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

// AdminStaff is a safe, read-only summary of a non-customer wallet user.
type AdminStaff struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

type AdminStaffStore interface {
	AdminPermissionChecker
	ListAdminStaff(context.Context, int) ([]AdminStaff, error)
}

type AdminStaffHandler struct {
	auth  *auth.Service
	store AdminStaffStore
}

func NewAdminStaffHandler(authService *auth.Service, store AdminStaffStore) http.Handler {
	h := &AdminStaffHandler{auth: authService, store: store}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/staff", h.list)
	return mux
}

func (h *AdminStaffHandler) list(w http.ResponseWriter, r *http.Request) {
	if !authorizeAdminPermission(w, r, h.auth, h.store, "admin.staff.read", "admin staff listing unavailable") {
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
	staff, err := h.store.ListAdminStaff(r.Context(), limit)
	if err != nil {
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "staff could not be loaded"})
		return
	}
	if staff == nil {
		staff = []AdminStaff{}
	}
	writeWalletJSON(w, http.StatusOK, map[string]any{"staff": staff})
}
