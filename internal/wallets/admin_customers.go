package wallets

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

var ErrAdminCustomerNotFound = errors.New("admin customer not found")

type AdminCustomer struct {
	ID              string     `json:"id"`
	Email           string     `json:"email"`
	Role            string     `json:"role"`
	Status          string     `json:"status"`
	AccountNumber   string     `json:"account_number"`
	PhoneE164       string     `json:"phone_e164,omitempty"`
	PhoneVerifiedAt *time.Time `json:"phone_verified_at,omitempty"`
	WalletCount     int        `json:"wallet_count,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
}
type AdminCustomerDetail struct {
	AdminCustomer
	Wallets []AdminWallet `json:"wallets"`
}
type AdminCustomersStore interface {
	ListAdminCustomers(context.Context, int) ([]AdminCustomer, error)
	GetAdminCustomer(context.Context, string) (AdminCustomerDetail, error)
}
type AdminCustomersHandler struct {
	auth  *auth.Service
	store AdminCustomersStore
}

func NewAdminCustomersHandler(authService *auth.Service, store AdminCustomersStore) http.Handler {
	h := &AdminCustomersHandler{auth: authService, store: store}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/customers", h.list)
	mux.HandleFunc("GET /v1/admin/customers/{id}", h.detail)
	return mux
}
func (h *AdminCustomersHandler) authorize(w http.ResponseWriter, r *http.Request) bool {
	if h.auth == nil || h.store == nil {
		writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "admin customer reads unavailable"})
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
func (h *AdminCustomersHandler) list(w http.ResponseWriter, r *http.Request) {
	if !h.authorize(w, r) {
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
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be between 1 and 100"})
			return
		}
		limit = n
	}
	items, err := h.store.ListAdminCustomers(r.Context(), limit)
	if err != nil {
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "customers could not be loaded"})
		return
	}
	if items == nil {
		items = []AdminCustomer{}
	}
	writeWalletJSON(w, http.StatusOK, map[string]any{"customers": items})
}
func (h *AdminCustomersHandler) detail(w http.ResponseWriter, r *http.Request) {
	if !h.authorize(w, r) {
		return
	}
	id := r.PathValue("id")
	if id == "" || len(id) > 128 {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid customer id"})
		return
	}
	item, err := h.store.GetAdminCustomer(r.Context(), id)
	if errors.Is(err, ErrAdminCustomerNotFound) {
		writeWalletJSON(w, http.StatusNotFound, map[string]string{"error": "customer not found"})
		return
	}
	if err != nil {
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "customer could not be loaded"})
		return
	}
	if item.Wallets == nil {
		item.Wallets = []AdminWallet{}
	}
	writeWalletJSON(w, http.StatusOK, item)
}
