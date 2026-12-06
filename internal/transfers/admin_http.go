package transfers

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

// AdminTransfer is a read-only operational view. Amount remains in the currency's
// integer minor units and is accompanied by its precision; ledger credentials are omitted.
type AdminTransfer struct {
	ID                  string    `json:"id"`
	ActorID             string    `json:"actor_id"`
	Reference           string    `json:"reference"`
	SourceWalletID      string    `json:"source_wallet_id"`
	DestinationWalletID string    `json:"destination_wallet_id"`
	Amount              string    `json:"amount"`
	Precision           int64     `json:"amount_precision"`
	Currency            string    `json:"currency"`
	Description         string    `json:"description"`
	Status              string    `json:"status"`
	CreatedAt           time.Time `json:"created_at"`
}

type AdminTransferListStore interface {
	ListAdminTransfers(context.Context, int) ([]AdminTransfer, error)
}

type AdminTransferHandler struct {
	auth  *auth.Service
	store AdminTransferListStore
}

func NewAdminTransferHandler(authService *auth.Service, store AdminTransferListStore) http.Handler {
	h := &AdminTransferHandler{auth: authService, store: store}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/transfers", h.list)
	return mux
}

func (h *AdminTransferHandler) list(w http.ResponseWriter, r *http.Request) {
	write := func(status int, body any) { writeTransferJSON(w, status, body) }
	if h.auth == nil || h.store == nil {
		write(http.StatusServiceUnavailable, map[string]string{"error": "admin transfer listing unavailable"})
		return
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		write(http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	user, err := h.auth.Authenticate(r.Context(), parts[1])
	if err != nil {
		write(http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	if user.Role != "admin" {
		write(http.StatusForbidden, map[string]string{"error": "administrator role required"})
		return
	}
	for key, values := range r.URL.Query() {
		if key != "limit" || len(values) != 1 {
			write(http.StatusBadRequest, map[string]string{"error": "invalid query parameters"})
			return
		}
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed < 1 || parsed > 100 {
			write(http.StatusBadRequest, map[string]string{"error": "limit must be between 1 and 100"})
			return
		}
		limit = parsed
	}
	items, err := h.store.ListAdminTransfers(r.Context(), limit)
	if err != nil {
		write(http.StatusInternalServerError, map[string]string{"error": "transfers could not be loaded"})
		return
	}
	if items == nil {
		items = []AdminTransfer{}
	}
	write(http.StatusOK, map[string]any{"transfers": items})
}
