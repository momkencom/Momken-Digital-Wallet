package transfers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/wallets"
)

type ReconciliationHandler struct {
	auth    *auth.Service
	service *ReconciliationService
	checker wallets.AdminPermissionChecker
}

func NewReconciliationHandler(a *auth.Service, s *ReconciliationService) http.Handler {
	return NewReconciliationHandlerWithAuthorization(a, s, nil)
}
func NewReconciliationHandlerWithAuthorization(a *auth.Service, s *ReconciliationService, checker wallets.AdminPermissionChecker) http.Handler {
	h := &ReconciliationHandler{auth: a, service: s, checker: checker}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/transfers/reconciliation", h.list)
	mux.HandleFunc("POST /v1/admin/transfers/reconciliation/{id}", h.reconcile)
	return mux
}
func (h *ReconciliationHandler) admin(w http.ResponseWriter, r *http.Request, permission string) bool {
	_, ok := wallets.AuthorizeAdminPermission(w, r, h.auth, h.checker, permission, "transfer reconciliation authorization unavailable")
	return ok
}

func (h *ReconciliationHandler) list(w http.ResponseWriter, r *http.Request) {
	if !h.admin(w, r, "admin.reconciliation.read") {
		return
	}
	if h.service == nil {
		writeTransferReconciliationError(w, http.StatusServiceUnavailable, "reconciliation unavailable")
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 100 {
			writeTransferReconciliationError(w, http.StatusBadRequest, "invalid limit")
			return
		}
		limit = n
	}
	items, err := h.service.List(r.Context(), limit)
	if err != nil {
		writeTransferReconciliationError(w, http.StatusInternalServerError, "reconciliation unavailable")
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
	if !h.admin(w, r, "admin.reconciliation.manage") {
		return
	}
	if h.service == nil {
		writeTransferReconciliationError(w, http.StatusServiceUnavailable, "reconciliation unavailable")
		return
	}
	item, err := h.service.Reconcile(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrReconciliationNotFound) {
		writeTransferReconciliationError(w, http.StatusNotFound, "not found")
		return
	}
	if err != nil {
		writeTransferReconciliationError(w, http.StatusBadGateway, "reconciliation failed")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"id": item.ID, "status": item.Status})
}

func NewReconciliationHandlerAtPath(a *auth.Service, s *ReconciliationService, checker wallets.AdminPermissionChecker, basePath string) http.Handler {
	h := &ReconciliationHandler{auth: a, service: s, checker: checker}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+basePath, h.list)
	mux.HandleFunc("POST "+basePath+"/{id}", h.reconcile)
	return mux
}

func writeTransferReconciliationError(w http.ResponseWriter, status int, message string) {
	writeTransferJSON(w, status, map[string]string{"error": message})
}
