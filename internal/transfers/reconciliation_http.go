package transfers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type ReconciliationHandler struct {
	auth    *auth.Service
	service *ReconciliationService
}

func NewReconciliationHandler(a *auth.Service, s *ReconciliationService) http.Handler {
	h := &ReconciliationHandler{auth: a, service: s}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/transfers/reconciliation", h.list)
	mux.HandleFunc("POST /v1/admin/transfers/reconciliation/{id}", h.reconcile)
	return mux
}
func (h *ReconciliationHandler) admin(w http.ResponseWriter, r *http.Request) bool {
	token := strings.TrimSpace(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	u, err := h.auth.Authenticate(r.Context(), token)
	if err != nil || u.Role != "admin" {
		http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
		return false
	}
	return true
}
func (h *ReconciliationHandler) list(w http.ResponseWriter, r *http.Request) {
	if !h.admin(w, r) {
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			http.Error(w, `{"error":"invalid limit"}`, http.StatusBadRequest)
			return
		}
		limit = n
	}
	items, err := h.service.List(r.Context(), limit)
	if err != nil {
		http.Error(w, `{"error":"reconciliation unavailable"}`, http.StatusInternalServerError)
		return
	}
	type row struct {
		ID        string `json:"id"`
		Status    string `json:"status"`
		CreatedAt any    `json:"created_at"`
	}
	out := make([]row, 0, len(items))
	for _, v := range items {
		out = append(out, row{v.ID, v.Status, v.CreatedAt})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"transfers": out})
}
func (h *ReconciliationHandler) reconcile(w http.ResponseWriter, r *http.Request) {
	if !h.admin(w, r) {
		return
	}
	item, err := h.service.Reconcile(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrReconciliationNotFound) {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	if err != nil {
		http.Error(w, `{"error":"reconciliation failed"}`, http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"id": item.ID, "status": item.Status})
}
