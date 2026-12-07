package phoneverification

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/recipients"
)

type Handler struct {
	auth    *auth.Service
	service *Service
}

func NewHandler(authService *auth.Service, service *Service) http.Handler {
	h := &Handler{auth: authService, service: service}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/auth/phone/otp", h.requestOTP)
	mux.HandleFunc("POST /v1/auth/phone/verify", h.verifyOTP)
	mux.HandleFunc("POST /v1/auth/phone/login/otp", h.requestLoginOTP)
	mux.HandleFunc("POST /v1/auth/phone/login/verify", h.verifyLoginOTP)
	return mux
}

type phoneRequest struct {
	Phone string `json:"phone"`
}
type verifyRequest struct {
	Phone string `json:"phone"`
	Code  string `json:"code"`
}

func (h *Handler) requestOTP(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "phone verification unavailable"})
		return
	}
	user, ok := h.currentUser(w, r)
	if !ok {
		return
	}
	var body phoneRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	result, err := h.service.Request(r.Context(), user.ID, body.Phone)
	if err != nil {
		writePhoneError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}
func (h *Handler) verifyOTP(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "phone verification unavailable"})
		return
	}
	user, ok := h.currentUser(w, r)
	if !ok {
		return
	}
	var body verifyRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	if err := h.service.Verify(r.Context(), user.ID, body.Phone, body.Code); err != nil {
		writePhoneError(w, err)
		return
	}
	identifier, _ := recipients.NormalizeIdentifier(body.Phone)
	writeJSON(w, http.StatusOK, map[string]string{"status": "verified", "phone_e164": identifier.Value})
}
func (h *Handler) requestLoginOTP(w http.ResponseWriter, r *http.Request) {
	if h.service == nil || h.auth == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "phone login unavailable"})
		return
	}
	var body phoneRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	identifier, err := recipients.NormalizeIdentifier(body.Phone)
	if err != nil || identifier.Type != recipients.IdentifierMobile {
		writePhoneError(w, ErrInvalidPhone)
		return
	}
	user, lookupErr := h.auth.VerifiedPhoneUser(r.Context(), identifier.Value)
	if lookupErr == nil {
		// Delivery and per-number rate-limit failures are intentionally not reflected in
		// the response: the client cannot use this endpoint to enumerate accounts.
		_, _ = h.service.Request(r.Context(), user.ID, identifier.Value)
	}
	now := time.Now().UTC()
	writeJSON(w, http.StatusAccepted, map[string]any{"delivery_status": StatusAccepted, "expires_at": now.Add(CodeTTL), "resend_after": now.Add(time.Minute)})
}

func (h *Handler) verifyLoginOTP(w http.ResponseWriter, r *http.Request) {
	if h.service == nil || h.auth == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "phone login unavailable"})
		return
	}
	var body verifyRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	identifier, err := recipients.NormalizeIdentifier(body.Phone)
	if err != nil || identifier.Type != recipients.IdentifierMobile {
		writePhoneError(w, ErrInvalidCode)
		return
	}
	user, err := h.auth.VerifiedPhoneUser(r.Context(), identifier.Value)
	if err != nil {
		writePhoneError(w, ErrInvalidCode)
		return
	}
	if err = h.service.Verify(r.Context(), user.ID, identifier.Value, body.Code); err != nil {
		writePhoneError(w, err)
		return
	}
	result, err := h.auth.LoginWithVerifiedPhone(r.Context(), identifier.Value)
	if err != nil {
		writePhoneError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (h *Handler) currentUser(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	if h.auth == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "phone verification authentication unavailable"})
		return auth.User{}, false
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	user, err := h.auth.Authenticate(r.Context(), parts[1])
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	if user.Role != "customer" || user.Status != "active" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "customer account required"})
		return auth.User{}, false
	}
	return user, true
}
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return false
	}
	return true
}
func writePhoneError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidPhone), errors.Is(err, ErrInvalidCode):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid phone or verification code"})
	case errors.Is(err, ErrRateLimited):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "verification rate limit exceeded"})
	case errors.Is(err, ErrPhoneAlreadyInUse):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "phone number is already associated with another account"})
	default:
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "WhatsApp verification is temporarily unavailable"})
	}
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
