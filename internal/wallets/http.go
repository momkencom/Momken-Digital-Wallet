package wallets

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type ProvisioningHandler struct {
	auth         *auth.Service
	provisioning *ProvisioningService
}

func NewProvisioningHandler(authService *auth.Service, provisioning *ProvisioningService) http.Handler {
	h := &ProvisioningHandler{auth: authService, provisioning: provisioning}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/wallets", h.list)
	mux.HandleFunc("POST /v1/wallets/provision", h.provision)
	return mux
}

func (h *ProvisioningHandler) list(w http.ResponseWriter, r *http.Request) {
	user, ok := h.currentUser(w, r)
	if !ok {
		return
	}
	if h.provisioning == nil {
		writeProvisioningError(w, ErrProvisioningUnavailable)
		return
	}
	wallets, err := h.provisioning.List(r.Context(), user)
	if err != nil {
		writeProvisioningError(w, err)
		return
	}
	writeWalletJSON(w, http.StatusOK, map[string]any{"wallets": wallets})
}

func (h *ProvisioningHandler) provision(w http.ResponseWriter, r *http.Request) {
	user, ok := h.currentUser(w, r)
	if !ok {
		return
	}
	if h.provisioning == nil {
		writeProvisioningError(w, ErrProvisioningUnavailable)
		return
	}
	wallets, err := h.provisioning.Provision(r.Context(), user)
	if err != nil {
		writeProvisioningError(w, err)
		return
	}
	writeWalletJSON(w, http.StatusCreated, map[string]any{"wallets": wallets})
}

func (h *ProvisioningHandler) currentUser(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	if h.auth == nil {
		writeProvisioningError(w, ErrProvisioningUnavailable)
		return auth.User{}, false
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		writeProvisioningError(w, auth.ErrUnauthenticated)
		return auth.User{}, false
	}
	user, err := h.auth.Authenticate(r.Context(), parts[1])
	if err != nil {
		writeProvisioningError(w, auth.ErrUnauthenticated)
		return auth.User{}, false
	}
	if (user.Role == "customer" || user.Role == "merchant") && user.PhoneVerifiedAt == nil {
		writeWalletJSON(w, http.StatusUnauthorized, map[string]string{"error": "phone verification required"})
		return auth.User{}, false
	}
	return user, true
}

func writeProvisioningError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, auth.ErrUnauthenticated):
		writeWalletJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
	case errors.Is(err, ErrProvisioningNotAllowed):
		writeWalletJSON(w, http.StatusForbidden, map[string]string{"error": "wallet provisioning is not allowed"})
	case errors.Is(err, ErrProvisioningNeedsReview):
		writeWalletJSON(w, http.StatusConflict, map[string]string{"error": "wallet provisioning requires operations review"})
	case errors.Is(err, ErrProvisioningUnavailable):
		writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "wallet provisioning is unavailable"})
	default:
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "wallet request could not be completed"})
	}
}

func writeWalletJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
