package purchases

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strings"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	limitspkg "github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/limits"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/transfers"
)

type Executor interface {
	Transfer(context.Context, transfers.Request) (transfers.Transfer, error)
}
type Handler struct {
	auth     *auth.Service
	executor Executor
}
type createRequest struct {
	SourceWalletID string `json:"source_wallet_id"`
	PointNumber    string `json:"point_number"`
	Amount         string `json:"amount"`
	Currency       string `json:"currency"`
	Description    string `json:"description"`
}

func NewHandler(a *auth.Service, e Executor) http.Handler {
	h := &Handler{auth: a, executor: e}
	m := http.NewServeMux()
	m.HandleFunc("POST /v1/purchases", h.create)
	return m
}
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.auth == nil {
		write(w, http.StatusServiceUnavailable, map[string]string{"error": "purchase authentication unavailable"})
		return
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		write(w, 401, map[string]string{"error": "authentication required"})
		return
	}
	user, err := h.auth.Authenticate(r.Context(), parts[1])
	if err != nil {
		write(w, 401, map[string]string{"error": "authentication required"})
		return
	}
	if user.Role != "customer" || user.Status != "active" {
		write(w, 403, map[string]string{"error": "customer account required"})
		return
	}
	if user.PhoneVerifiedAt == nil {
		write(w, 401, map[string]string{"error": "phone verification required"})
		return
	}
	if h.executor == nil {
		write(w, http.StatusServiceUnavailable, map[string]string{"error": "purchase service unavailable"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	var body createRequest
	if err = dec.Decode(&body); err != nil {
		write(w, 400, map[string]string{"error": "invalid purchase request"})
		return
	}
	if err = dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		write(w, 400, map[string]string{"error": "invalid purchase request"})
		return
	}
	body.SourceWalletID = strings.TrimSpace(body.SourceWalletID)
	body.PointNumber = strings.TrimSpace(body.PointNumber)
	body.Description = strings.TrimSpace(body.Description)
	invalid := body.SourceWalletID == "" || len(body.SourceWalletID) > 128 || len(body.PointNumber) < 6 || len(body.PointNumber) > 12 || !digits(body.PointNumber) || len(body.Amount) == 0 || len(body.Amount) > 78 || body.Currency != strings.TrimSpace(body.Currency) || (body.Currency != "YER" && body.Currency != "SAR" && body.Currency != "USD") || len([]rune(body.Description)) > 240
	if invalid {
		write(w, 400, map[string]string{"error": "invalid purchase details"})
		return
	}
	amount, ok := new(big.Int).SetString(body.Amount, 10)
	if !ok || amount.Sign() <= 0 || amount.String() != body.Amount {
		write(w, 400, map[string]string{"error": "amount must be a positive integer in currency minor units"})
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if key == "" || len(key) > 128 || strings.TrimSpace(key) != key {
		write(w, 400, map[string]string{"error": "valid Idempotency-Key header required"})
		return
	}
	result, err := h.executor.Transfer(r.Context(), transfers.Request{ActorID: user.ID, IdempotencyKey: key, SourceWalletID: body.SourceWalletID, DestinationWalletID: body.PointNumber, Amount: amount, Currency: body.Currency, Description: body.Description, ApplyMerchantFee: true, LimitOperation: "merchant_purchase"})
	if err != nil {
		switch {
		case errors.Is(err, transfers.ErrInvalidTransfer):
			write(w, 400, map[string]string{"error": "invalid purchase or no approved currency policy"})
		case errors.Is(err, transfers.ErrUnauthorized):
			write(w, 403, map[string]string{"error": "wallet or merchant point access denied"})
		case errors.Is(err, transfers.ErrIdempotencyConflict):
			write(w, 409, map[string]string{"error": "idempotency key conflict"})
		case errors.Is(err, limitspkg.ErrLimitExceeded):
			write(w, 429, map[string]string{"error": "approved purchase velocity limit exceeded"})
		case errors.Is(err, limitspkg.ErrPolicyUnavailable):
			write(w, 503, map[string]string{"error": "no approved purchase limit policy is available"})
		case errors.Is(err, limitspkg.ErrPolicyDisabled):
			write(w, 422, map[string]string{"error": "merchant purchases are disabled by policy"})
		case errors.Is(err, limitspkg.ErrReservationConflict), errors.Is(err, limitspkg.ErrReservationReleased):
			write(w, 409, map[string]string{"error": "transaction limit reservation conflict"})
		case errors.Is(err, transfers.ErrOutcomeUnknown):
			write(w, 202, response(result, body.PointNumber))
		default:
			write(w, 500, map[string]string{"error": "purchase could not be completed"})
		}
		return
	}
	status := 202
	if result.Status == transfers.StatusApplied {
		status = 201
	} else if result.Status == transfers.StatusRejected {
		status = 422
	}
	write(w, status, response(result, body.PointNumber))
}
func response(t transfers.Transfer, point string) map[string]any {
	feeAmount := t.FeeAmount
	if feeAmount == "" {
		feeAmount = "0"
	}
	merchantNetAmount := t.MerchantNetAmount
	if merchantNetAmount == "" {
		merchantNetAmount = t.Amount
	}
	return map[string]any{"purchase": map[string]any{
		"id": t.ID, "point_number": point, "amount": t.Amount, "gross_amount": t.Amount,
		"fee_amount": feeAmount, "merchant_net_amount": merchantNetAmount,
		"currency": t.Currency, "status": t.Status, "description": t.Description, "created_at": t.CreatedAt,
	}}
}
func digits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 48 || s[i] > 57 {
			return false
		}
	}
	return true
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
