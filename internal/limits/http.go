package limits

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/wallets"
)

type Handler struct {
	auth    *auth.Service
	service *Service
	checker wallets.AdminPermissionChecker
}

func NewHandlerWithAuthorization(a *auth.Service, service *Service, checker wallets.AdminPermissionChecker) http.Handler {
	h := &Handler{auth: a, service: service, checker: checker}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/transaction-limit-policies", h.list)
	mux.HandleFunc("POST /v1/admin/transaction-limit-policies", h.create)
	mux.HandleFunc("POST /v1/admin/transaction-limit-policies/{currency}/{actor_role}/{operation_type}/{version}/approve", h.approve)
	return mux
}
func (h *Handler) admin(w http.ResponseWriter, r *http.Request, permission string) bool {
	_, ok := wallets.AuthorizeAdminPermission(w, r, h.auth, h.checker, permission, "transaction limit policy authorization unavailable")
	return ok
}
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	if !h.admin(w, r, "admin.transaction_limits.read") {
		return
	}
	items, err := h.service.List(r.Context(), r.URL.Query().Get("currency"), r.URL.Query().Get("actor_role"), r.URL.Query().Get("operation_type"))
	if err != nil {
		writeLimitJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid policy filter"})
		return
	}
	writeLimitJSON(w, http.StatusOK, map[string]any{"policies": items})
}
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	actor, ok := wallets.AuthorizeAdminPermission(w, r, h.auth, h.checker, "admin.transaction_limits.manage", "transaction limit policy authorization unavailable")
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var body DraftRequest
	if decoder.Decode(&body) != nil {
		writeLimitJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeLimitJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	policy, err := h.service.CreateDraft(r.Context(), actor.ID, body)
	if err != nil {
		if errors.Is(err, ErrInvalidPolicy) {
			writeLimitJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid transaction limit policy"})
		} else {
			writeLimitJSON(w, http.StatusConflict, map[string]string{"error": "transaction limit policy draft could not be created"})
		}
		return
	}
	writeLimitJSON(w, http.StatusCreated, map[string]any{"policy": policy})
}
func (h *Handler) approve(w http.ResponseWriter, r *http.Request) {
	actor, ok := wallets.AuthorizeAdminPermission(w, r, h.auth, h.checker, "admin.transaction_limits.manage", "transaction limit policy authorization unavailable")
	if !ok {
		return
	}
	version, err := strconv.ParseInt(r.PathValue("version"), 10, 64)
	if err != nil {
		writeLimitJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid policy version"})
		return
	}
	policy, err := h.service.Approve(r.Context(), actor.ID, r.PathValue("currency"), r.PathValue("actor_role"), r.PathValue("operation_type"), version)
	if err != nil {
		switch {
		case errors.Is(err, ErrSelfApproval):
			writeLimitJSON(w, http.StatusForbidden, map[string]string{"error": "a different administrator must approve this limit policy"})
		case errors.Is(err, ErrNotFound):
			writeLimitJSON(w, http.StatusNotFound, map[string]string{"error": "transaction limit policy not found"})
		case errors.Is(err, ErrNotDraft):
			writeLimitJSON(w, http.StatusConflict, map[string]string{"error": "transaction limit policy is not awaiting approval"})
		default:
			writeLimitJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "transaction limit policy approval failed"})
		}
		return
	}
	writeLimitJSON(w, http.StatusOK, map[string]any{"policy": policy})
}
func writeLimitJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
