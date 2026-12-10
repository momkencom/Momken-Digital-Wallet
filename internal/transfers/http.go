package transfers

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	limitspkg "github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/limits"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/recipients"
)

type RecipientResolver interface {
	ResolveRecipientWallet(ctx context.Context, identifier recipients.Identifier, currency string) (string, error)
}
type RecipientLookupResolver interface {
	LookupRecipient(ctx context.Context, actorID string, identifier recipients.Identifier, currency string) (recipients.Details, error)
}

type PageCursor struct {
	CreatedAt time.Time `json:"created_at"`
	ID        string    `json:"id"`
}

type HistoryStore interface {
	ListByActor(context.Context, string, int, *PageCursor) ([]Transfer, error)
	GetByActor(context.Context, string, string) (Transfer, bool, error)
}

type Handler struct {
	auth       *auth.Service
	service    *Service
	recipients RecipientResolver
	history    HistoryStore
}

func NewHandler(authService *auth.Service, service *Service, resolver RecipientResolver, history ...HistoryStore) http.Handler {
	h := &Handler{auth: authService, service: service, recipients: resolver}
	if len(history) > 0 {
		h.history = history[0]
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/transfers", h.create)
	mux.HandleFunc("GET /v1/transfers", h.list)
	mux.HandleFunc("GET /v1/transfers/{id}", h.get)
	mux.HandleFunc("POST /v1/recipients/lookup", h.lookupRecipient)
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
	ID           string                `json:"id"`
	Amount       string                `json:"amount"`
	Currency     string                `json:"currency"`
	Status       string                `json:"status"`
	Direction    string                `json:"direction,omitempty"`
	Counterparty *counterpartyResponse `json:"counterparty,omitempty"`
	Description  string                `json:"description,omitempty"`
	CreatedAt    *time.Time            `json:"created_at,omitempty"`
}
type counterpartyResponse struct {
	DisplayName         string `json:"display_name"`
	AccountNumberMasked string `json:"account_number_masked,omitempty"`
}

type recipientLookupRequest struct {
	Identifier string `json:"identifier"`
	Currency   string `json:"currency"`
}

func (h *Handler) lookupRecipient(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.auth == nil {
		writeTransferJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "recipient lookup authentication unavailable"})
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
	if h.recipients == nil {
		writeTransferJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "recipient lookup unavailable"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var body recipientLookupRequest
	if err := decoder.Decode(&body); err != nil || body.Identifier == "" || body.Currency != strings.TrimSpace(body.Currency) || (body.Currency != "YER" && body.Currency != "SAR" && body.Currency != "USD") {
		writeTransferJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid recipient lookup request"})
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeTransferJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid recipient lookup request"})
		return
	}
	identifier, err := recipients.NormalizeIdentifier(body.Identifier)
	if err != nil {
		writeTransferJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid recipient identifier"})
		return
	}
	resolver, ok := h.recipients.(RecipientLookupResolver)
	if !ok {
		writeTransferJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "recipient lookup unavailable"})
		return
	}
	details, err := resolver.LookupRecipient(r.Context(), user.ID, identifier, body.Currency)
	if errors.Is(err, recipients.ErrRecipientNotFound) {
		writeTransferJSON(w, http.StatusNotFound, map[string]string{"error": "recipient not found or unavailable"})
		return
	}
	if errors.Is(err, recipients.ErrLookupRateLimited) {
		writeTransferJSON(w, http.StatusTooManyRequests, map[string]string{"error": "recipient lookup rate limit exceeded"})
		return
	}
	if err != nil {
		writeTransferJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "recipient lookup unavailable"})
		return
	}
	name := strings.TrimSpace(details.DisplayName)
	if name == "" {
		name = "Momken customer"
	}
	writeTransferJSON(w, http.StatusOK, map[string]any{"recipient": map[string]string{
		"display_name":          name,
		"account_number_masked": maskAccountNumber(details.AccountNumber),
		"currency":              details.Currency,
	}})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	if h == nil || h.auth == nil {
		writeTransferJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "transfer authentication unavailable"})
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
	if h.service == nil || h.recipients == nil {
		writeTransferJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "transfers unavailable"})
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
		case errors.Is(err, limitspkg.ErrLimitExceeded):
			writeTransferJSON(w, http.StatusTooManyRequests, map[string]string{"error": "approved transaction velocity limit exceeded"})
		case errors.Is(err, limitspkg.ErrPolicyUnavailable):
			writeTransferJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "no approved transaction limit policy is available"})
		case errors.Is(err, limitspkg.ErrPolicyDisabled):
			writeTransferJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "wallet transfers are disabled by policy"})
		case errors.Is(err, limitspkg.ErrReservationConflict), errors.Is(err, limitspkg.ErrReservationReleased):
			writeTransferJSON(w, http.StatusConflict, map[string]string{"error": "transaction limit reservation conflict"})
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

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	if h.history == nil {
		writeTransferJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "transfer history unavailable"})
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
	for key, values := range r.URL.Query() {
		if (key != "limit" && key != "cursor") || len(values) != 1 {
			writeTransferJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid query parameters"})
			return
		}
	}
	limit := 20
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 100 {
			writeTransferJSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be between 1 and 100"})
			return
		}
		limit = parsed
	}
	var cursor *PageCursor
	if raw := r.URL.Query().Get("cursor"); raw != "" {
		decoded, err := decodePageCursor(raw)
		if err != nil {
			writeTransferJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid cursor"})
			return
		}
		cursor = &decoded
	}
	rows, err := h.history.ListByActor(r.Context(), user.ID, limit+1, cursor)
	if err != nil {
		writeTransferJSON(w, http.StatusInternalServerError, map[string]string{"error": "transfer history could not be loaded"})
		return
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		last := rows[len(rows)-1]
		next = encodePageCursor(PageCursor{CreatedAt: last.CreatedAt, ID: last.ID})
	}
	items := make([]transferResponse, 0, len(rows))
	for _, row := range rows {
		items = append(items, publicTransfer(row))
	}
	writeTransferJSON(w, http.StatusOK, map[string]any{"transfers": items, "next_cursor": next})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	if h.history == nil {
		writeTransferJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "transfer history unavailable"})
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
	id := r.PathValue("id")
	if id == "" || len(id) > 128 {
		writeTransferJSON(w, http.StatusNotFound, map[string]string{"error": "transfer not found"})
		return
	}
	row, found, err := h.history.GetByActor(r.Context(), user.ID, id)
	if err != nil {
		writeTransferJSON(w, http.StatusInternalServerError, map[string]string{"error": "transfer could not be loaded"})
		return
	}
	if !found {
		writeTransferJSON(w, http.StatusNotFound, map[string]string{"error": "transfer not found"})
		return
	}
	writeTransferJSON(w, http.StatusOK, publicTransfer(row))
}

func publicTransfer(row Transfer) transferResponse {
	createdAt := row.CreatedAt
	response := transferResponse{ID: row.ID, Amount: row.Amount, Currency: row.Currency, Status: row.Status, Direction: row.Direction, Description: row.Description, CreatedAt: &createdAt}
	if row.CounterpartyName != "" {
		response.Counterparty = &counterpartyResponse{DisplayName: row.CounterpartyName, AccountNumberMasked: maskAccountNumber(row.CounterpartyAccountNumber)}
	}
	return response
}

func maskAccountNumber(value string) string {
	if len(value) < 4 {
		return ""
	}
	return "••••••••" + value[len(value)-4:]
}

func encodePageCursor(cursor PageCursor) string {
	data, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(data)
}

func decodePageCursor(raw string) (PageCursor, error) {
	var cursor PageCursor
	data, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return cursor, err
	}
	if len(data) > 512 {
		return cursor, errors.New("cursor too large")
	}
	if err := json.Unmarshal(data, &cursor); err != nil {
		return cursor, err
	}
	if cursor.ID == "" || len(cursor.ID) > 128 || cursor.CreatedAt.IsZero() {
		return cursor, errors.New("invalid cursor fields")
	}
	return cursor, nil
}

func (h *Handler) currentUser(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	if h.auth == nil {
		writeTransferJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "transfers unavailable"})
		return auth.User{}, false
	}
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
	if user.Role == "customer" && user.PhoneVerifiedAt == nil {
		writeTransferJSON(w, http.StatusUnauthorized, map[string]string{"error": "phone verification required"})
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
