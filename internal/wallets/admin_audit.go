package wallets

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type AdminAuditEvent struct {
	ID            int64     `json:"id"`
	ActorUserID   string    `json:"actor_user_id"`
	ActorEmail    string    `json:"actor_email"`
	Action        string    `json:"action"`
	TargetType    string    `json:"target_type"`
	TargetID      string    `json:"target_id"`
	CorrelationID string    `json:"correlation_id"`
	OccurredAt    time.Time `json:"occurred_at"`
}
type AdminAuditStore interface {
	ListAdminAuditEvents(context.Context, int) ([]AdminAuditEvent, error)
}
type AdminAuditHandler struct {
	auth  *auth.Service
	store AdminAuditStore
}

func NewAdminAuditHandler(authService *auth.Service, store AdminAuditStore) http.Handler {
	h := &AdminAuditHandler{auth: authService, store: store}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/audit-events", h.list)
	return mux
}
func (h *AdminAuditHandler) list(w http.ResponseWriter, r *http.Request) {
	if h.auth == nil || h.store == nil {
		writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "admin audit listing unavailable"})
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
	events, err := h.store.ListAdminAuditEvents(r.Context(), limit)
	if err != nil {
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "audit events could not be loaded"})
		return
	}
	if events == nil {
		events = []AdminAuditEvent{}
	}
	writeWalletJSON(w, http.StatusOK, map[string]any{"events": events})
}
