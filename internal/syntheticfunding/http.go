package syntheticfunding

import (
	"encoding/json"
	"errors"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"io"
	"math/big"
	"net/http"
	"strings"
)

type Handler struct {
	auth    *auth.Service
	service *Service
}

func NewHandler(a *auth.Service, s *Service) http.Handler {
	h := &Handler{auth: a, service: s}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/admin/synthetic-fundings", h.fund)
	return mux
}

type fundRequest struct {
	WalletID string `json:"wallet_id"`
	Currency string `json:"currency"`
	Amount   string `json:"amount"`
}

func (h *Handler) fund(w http.ResponseWriter, r *http.Request) {
	if h.auth == nil || h.service == nil {
		write(w, http.StatusServiceUnavailable, map[string]string{"error": "synthetic funding is unavailable"})
		return
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		write(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	user, err := h.auth.Authenticate(r.Context(), parts[1])
	if err != nil {
		write(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return
	}
	if user.Role != "admin" {
		write(w, http.StatusForbidden, map[string]string{"error": "administrator role required"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var body fundRequest
	if dec.Decode(&body) != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	amount, ok := new(big.Int).SetString(body.Amount, 10)
	if !ok || amount.String() != body.Amount {
		write(w, http.StatusBadRequest, map[string]string{"error": "amount must be a positive integer string"})
		return
	}
	result, err := h.service.Fund(r.Context(), Request{ActorID: user.ID, IdempotencyKey: r.Header.Get("Idempotency-Key"), WalletID: body.WalletID, Currency: body.Currency, Amount: amount})
	if err != nil {
		switch {
		case errors.Is(err, ErrDisabled):
			write(w, http.StatusServiceUnavailable, map[string]string{"error": "synthetic funding is disabled or its source is unavailable"})
		case errors.Is(err, ErrInvalid):
			write(w, http.StatusUnprocessableEntity, map[string]string{"error": "funding request or approved currency policy is invalid"})
		case errors.Is(err, ErrConflict):
			write(w, http.StatusConflict, map[string]string{"error": "idempotency key conflict"})
		case errors.Is(err, ErrUnknown):
			write(w, http.StatusConflict, map[string]string{"error": "funding outcome requires reconciliation; retry with the same idempotency key"})
		default:
			write(w, http.StatusInternalServerError, map[string]string{"error": "funding request could not be completed"})
		}
		return
	}
	write(w, http.StatusOK, map[string]any{"funding": map[string]any{"id": result.ID, "wallet_id": result.WalletID, "currency": result.Currency, "amount": result.Amount, "status": result.Status, "blnk_transaction_id": result.BlnkTransactionID}})
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
