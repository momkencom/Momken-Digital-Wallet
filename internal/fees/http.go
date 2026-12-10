package fees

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

func NewHandler(a *auth.Service, service *Service) http.Handler {
	return NewHandlerWithAuthorization(a, service, nil)
}

func NewHandlerWithAuthorization(a *auth.Service, service *Service, checker wallets.AdminPermissionChecker) http.Handler {
	h := &Handler{auth: a, service: service, checker: checker}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/merchant-fee-policies", h.list)
	mux.HandleFunc("POST /v1/admin/merchant-fee-policies", h.create)
	mux.HandleFunc("POST /v1/admin/merchant-fee-policies/{currency}/{version}/approve", h.approve)
	return mux
}

func (h *Handler) admin(w http.ResponseWriter, r *http.Request, permission string) (auth.User, bool) {
	return wallets.AuthorizeAdminPermission(w, r, h.auth, h.checker, permission, "merchant fee policy authorization unavailable")
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r, "admin.merchant_fees.read"); !ok {
		return
	}
	items, err := h.service.List(r.Context(), r.URL.Query().Get("currency"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid currency filter"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policies": items})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.admin(w, r, "admin.merchant_fees.manage")
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var body DraftRequest
	if decoder.Decode(&body) != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	policy, err := h.service.CreateDraft(r.Context(), actor.ID, body)
	if err != nil {
		if errors.Is(err, ErrInvalidFeePolicy) {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid merchant fee policy"})
		} else {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "merchant fee policy draft could not be created"})
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"policy": policy})
}

func (h *Handler) approve(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.admin(w, r, "admin.merchant_fees.manage")
	if !ok {
		return
	}
	version, err := strconv.ParseInt(r.PathValue("version"), 10, 64)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid policy version"})
		return
	}
	policy, err := h.service.Approve(r.Context(), actor.ID, r.PathValue("currency"), version)
	if err != nil {
		switch {
		case errors.Is(err, ErrSelfApproval):
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "a different administrator must approve this fee policy"})
		case errors.Is(err, ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "fee policy not found"})
		case errors.Is(err, ErrNotDraft):
			writeJSON(w, http.StatusConflict, map[string]string{"error": "fee policy is not awaiting approval"})
		case errors.Is(err, ErrBalanceUnverified):
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "platform fee balance could not be verified"})
		default:
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "fee policy approval failed"})
		}
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"policy": policy})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
