package transfers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strings"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/recipients"
)

type RecipientResolver interface {
	ResolveRecipientWallet(ctx context.Context, identifier recipients.Identifier, currency string) (string, error)
}

type Handler struct {
	auth       *auth.Service
	service    *Service
	recipients RecipientResolver
}

func NewHandler(authService *auth.Service, service *Service, resolver RecipientResolver) http.Handler {
	h := &Handler{auth: authService, service: service, recipients: resolver}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/transfers", h.create)
	return mux
}

type createTransferRequest struct {
	SourceWalletID        string `json:"source_wallet_id"`
	DestinationIdentifier string `json:"destination"`
	Amount                string `json:"amount"`
	Currency              string `json:"currency"`
	Description           string `json:"description"`
}

type transferResponse struct {
	ID          string `json:"id"`
	Amount      string `json:"amount"`
	Currency    string `json:"currency"`
	Status      string `json:"status"`
	Description string `json:"description,omitempty"`
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	if h.auth == nil || h.service == nil || h.recipients == nil {
		writeTransferJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "transfers unavailable"})
		return
	}
	user, ok := h.currentUser(w, r)
	if !ok {
		return
	}
	if user.Role != "customer" {
		writeTransferJSON(w, http.StatusForbidden, map[string]string{"error": "customer account required"})
		return
	}
	var body createTransferRequest
	if !decodeTransferJSON(w, r, &body) {
		return
	}
	key := r.Header.Get("Idempotency-Key")
	if key == "" || len(key) > 128 || strings.TrimSpace(key) != key {
		writeTransferJSON(w, http.StatusBadRequest, map[string]string{"error": "valid Idempotency-Key header required"})
		return
	}
	if body.Amount == "" || len(body.Amount) > 78 {
		writeTransferJSON(w, http.StatusBadRequest, map[string]string{"error": "amount must be a positive integer in currency minor units"})
		return
	}
	amount, ok := new(big.Int).SetString(body.Amount, 10)
	if !ok || amount.Sign() <= 0 || amount.String() != body.Amount {
		writeTransferJSON(w, http.StatusBadRequest, map[string]string{"error": "amount must be a positive integer in currency minor units"})
		return
	}
	identifier, err := recipients.NormalizeIdentifier(body.DestinationIdentifier)
	if err != nil {
		writeTransferJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid destination identifier"})
		return
	}
	destinationWalletID, err := h.recipients.ResolveRecipientWallet(r.Context(), identifier, body.Currency)
	if err != nil {
		writeTransferJSON(w, http.StatusNotFound, map[string]string{"error": "recipient wallet not found or unavailable"})
		return
	}
	result, err := h.service.Transfer(r.Context(), Request{
		ActorID: user.ID, IdempotencyKey: key, SourceWalletID: body.SourceWalletID,
		DestinationWalletID: destinationWalletID, Amount: amount, Currency: body.Currency,
		Description: body.Description,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrInvalidTransfer):
			writeTransferJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid transfer or no approved currency policy"})
		case errors.Is(err, ErrUnauthorized):
			writeTransferJSON(w, http.StatusForbidden, map[string]string{"error": "source wallet access denied"})
		case errors.Is(err, ErrIdempotencyConflict):
			writeTransferJSON(w, http.StatusConflict, map[string]string{"error": "idempotency key conflict"})
		case errors.Is(err, ErrOutcomeUnknown):
			writeTransferJSON(w, http.StatusAccepted, transferResponse{ID: result.ID, Amount: result.Amount, Currency: result.Currency, Status: StatusUnknown})
		default:
			writeTransferJSON(w, http.StatusInternalServerError, map[string]string{"error": "transfer could not be completed"})
		}
		return
	}
	statusCode := http.StatusAccepted
	if result.Status == StatusApplied {
		statusCode = http.StatusCreated
	}
	if result.Status == StatusRejected {
		statusCode = http.StatusUnprocessableEntity
	}
	writeTransferJSON(w, statusCode, transferResponse{ID: result.ID, Amount: result.Amount, Currency: result.Currency, Status: result.Status, Description: result.Description})
}

func (h *Handler) currentUser(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		writeTransferJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	user, err := h.auth.Authenticate(r.Context(), parts[1])
	if err != nil {
		writeTransferJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	return user, true
}

func decodeTransferJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		writeTransferJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeTransferJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	return true
}

func writeTransferJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
