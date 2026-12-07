package wallets

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type AdminAuditEvent struct {
	ID            int64           `json:"id"`
	ActorUserID   string          `json:"actor_user_id"`
	ActorEmail    string          `json:"actor_email"`
	Action        string          `json:"action"`
	TargetType    string          `json:"target_type"`
	TargetID      string          `json:"target_id"`
	CorrelationID string          `json:"correlation_id"`
	OccurredAt    time.Time       `json:"occurred_at"`
	Details       json.RawMessage `json:"details,omitempty"`
}
type AdminAuditStore interface {
	AdminPermissionChecker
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
	if !authorizeAdminPermission(w, r, h.auth, h.store, "admin.audit.read", "admin audit listing unavailable") {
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
