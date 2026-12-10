package purchases

import (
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

type RefundHandler struct {
	auth     *auth.Service
	executor Executor
}

type refundRequest struct {
	SourceWalletID string `json:"source_wallet_id"`
	Amount         string `json:"amount"`
	Currency       string `json:"currency"`
}

func NewRefundHandler(a *auth.Service, executor Executor) http.Handler {
	h := &RefundHandler{auth: a, executor: executor}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/merchant/purchases/{id}/refund", h.refund)
	return mux
}

func (h *RefundHandler) refund(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.auth == nil {
		write(w, http.StatusServiceUnavailable, map[string]string{"error": "purchase refund authentication unavailable"})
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
	if user.Role != "merchant" || user.Status != "active" {
		write(w, http.StatusForbidden, map[string]string{"error": "active merchant account required"})
		return
	}
	if user.PhoneVerifiedAt == nil {
		write(w, http.StatusUnauthorized, map[string]string{"error": "phone verification required"})
		return
	}
	if h.executor == nil {
		write(w, http.StatusServiceUnavailable, map[string]string{"error": "purchase refund service unavailable"})
		return
	}
	purchaseID := strings.TrimSpace(r.PathValue("id"))
	if purchaseID == "" || len(purchaseID) > 128 {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid purchase reference"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var body refundRequest
	if err := decoder.Decode(&body); err != nil {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid refund request"})
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid refund request"})
		return
	}
	body.SourceWalletID = strings.TrimSpace(body.SourceWalletID)
	if body.SourceWalletID == "" || len(body.SourceWalletID) > 128 ||
		len(body.Amount) == 0 || len(body.Amount) > 78 ||
		body.Currency != strings.TrimSpace(body.Currency) ||
		(body.Currency != "YER" && body.Currency != "SAR" && body.Currency != "USD") {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid refund details"})
		return
	}
	amount, ok := new(big.Int).SetString(body.Amount, 10)
	if !ok || amount.Sign() <= 0 || amount.String() != body.Amount {
		write(w, http.StatusBadRequest, map[string]string{"error": "amount must be a positive integer in currency minor units"})
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if key == "" || len(key) > 128 || strings.TrimSpace(key) != key {
		write(w, http.StatusBadRequest, map[string]string{"error": "valid Idempotency-Key header required"})
		return
	}
	result, err := h.executor.Transfer(r.Context(), transfers.Request{
		ActorID: user.ID, IdempotencyKey: key, SourceWalletID: body.SourceWalletID,
		DestinationWalletID: purchaseID, Amount: amount, Currency: body.Currency,
		Description: "Merchant purchase refund", ReferencePrefix: "purchase_refund_", ParentOperationID: purchaseID, LimitOperation: "merchant_refund",
	})
	if err != nil {
		switch {
		case errors.Is(err, transfers.ErrInvalidTransfer):
			write(w, http.StatusBadRequest, map[string]string{"error": "invalid refund or unavailable currency policy"})
		case errors.Is(err, transfers.ErrUnauthorized):
			write(w, http.StatusForbidden, map[string]string{"error": "purchase or merchant wallet access denied"})
		case errors.Is(err, ErrRefundPolicyMismatch):
			write(w, http.StatusConflict, map[string]string{"error": "refund currency precision changed; manual review required"})
		case errors.Is(err, ErrRefundLimitExceeded):
			write(w, http.StatusUnprocessableEntity, map[string]string{"error": "refund amount exceeds the remaining refundable purchase amount"})
		case errors.Is(err, transfers.ErrIdempotencyConflict):
			write(w, http.StatusConflict, map[string]string{"error": "idempotency key conflict"})
		case errors.Is(err, limitspkg.ErrLimitExceeded):
			write(w, http.StatusTooManyRequests, map[string]string{"error": "approved refund velocity limit exceeded"})
		case errors.Is(err, limitspkg.ErrPolicyUnavailable):
			write(w, http.StatusServiceUnavailable, map[string]string{"error": "no approved refund limit policy is available"})
		case errors.Is(err, limitspkg.ErrPolicyDisabled):
			write(w, http.StatusUnprocessableEntity, map[string]string{"error": "merchant refunds are disabled by policy"})
		case errors.Is(err, limitspkg.ErrReservationConflict), errors.Is(err, limitspkg.ErrReservationReleased):
			write(w, http.StatusConflict, map[string]string{"error": "transaction limit reservation conflict"})
		case errors.Is(err, transfers.ErrOutcomeUnknown):
			write(w, http.StatusAccepted, refundResponse(result, purchaseID))
		default:
			write(w, http.StatusInternalServerError, map[string]string{"error": "refund could not be completed"})
		}
		return
	}
	status := http.StatusAccepted
	if result.Status == transfers.StatusApplied {
		status = http.StatusCreated
	} else if result.Status == transfers.StatusRejected {
		status = http.StatusUnprocessableEntity
	}
	write(w, status, refundResponse(result, purchaseID))
}

func refundResponse(refund transfers.Transfer, purchaseID string) map[string]any {
	feeAmount := refund.FeeAmount
	if feeAmount == "" {
		feeAmount = "0"
	}
	merchantNetAmount := refund.MerchantNetAmount
	if merchantNetAmount == "" {
		merchantNetAmount = refund.Amount
	}
	return map[string]any{"refund": map[string]any{
		"id": refund.ID, "purchase_id": purchaseID, "amount": refund.Amount,
		"gross_amount": refund.Amount, "fee_amount": feeAmount, "merchant_net_amount": merchantNetAmount,
		"currency": refund.Currency, "status": refund.Status, "created_at": refund.CreatedAt,
	}}
}
