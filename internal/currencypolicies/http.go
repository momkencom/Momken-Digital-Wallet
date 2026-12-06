package currencypolicies

import (
	"encoding/json"
	"errors"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"io"
	"net/http"
	"strconv"
	"strings"
)

type Handler struct {
	auth    *auth.Service
	service *Service
}

func NewHandler(a *auth.Service, s *Service) http.Handler {
	h := &Handler{auth: a, service: s}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/currency-policies", h.list)
	mux.HandleFunc("POST /v1/admin/currency-policies", h.create)
	mux.HandleFunc("POST /v1/admin/currency-policies/{currency}/{version}/approve", h.approve)
	return mux
}
func (h *Handler) admin(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	if h.auth == nil {
		write(w, http.StatusServiceUnavailable, map[string]string{"error": "currency policy service unavailable"})
		return auth.User{}, false
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		write(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	u, err := h.auth.Authenticate(r.Context(), parts[1])
	if err != nil {
		write(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	if u.Role != "admin" {
		write(w, http.StatusForbidden, map[string]string{"error": "administrator role required"})
		return auth.User{}, false
	}
	return u, true
}
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r); !ok {
		return
	}
	items, err := h.service.List(r.Context(), r.URL.Query().Get("currency"))
	if err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid currency filter"})
		return
	}
	write(w, http.StatusOK, map[string]any{"policies": items})
}
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	u, ok := h.admin(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var body DraftRequest
	if dec.Decode(&body) != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	p, err := h.service.CreateDraft(r.Context(), u.ID, body)
	if err != nil {
		if errors.Is(err, ErrInvalid) {
			write(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid currency policy"})
		} else {
			write(w, http.StatusConflict, map[string]string{"error": "currency policy draft could not be created"})
		}
		return
	}
	write(w, http.StatusCreated, map[string]any{"policy": p})
}
func (h *Handler) approve(w http.ResponseWriter, r *http.Request) {
	u, ok := h.admin(w, r)
	if !ok {
		return
	}
	version, err := strconv.ParseInt(r.PathValue("version"), 10, 64)
	if err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid policy version"})
		return
	}
	p, err := h.service.Approve(r.Context(), u.ID, r.PathValue("currency"), version)
	if err != nil {
		switch {
		case errors.Is(err, ErrSelfApproval):
			write(w, http.StatusForbidden, map[string]string{"error": "a different administrator must approve this draft"})
		case errors.Is(err, ErrNotFound):
			write(w, http.StatusNotFound, map[string]string{"error": "currency policy not found"})
		case errors.Is(err, ErrNotDraft):
			write(w, http.StatusConflict, map[string]string{"error": "currency policy is not awaiting approval"})
		default:
			write(w, http.StatusUnprocessableEntity, map[string]string{"error": "currency policy approval failed"})
		}
		return
	}
	write(w, http.StatusOK, map[string]any{"policy": p})
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
