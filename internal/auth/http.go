package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/recipients"
)

type contextKey string

const userContextKey contextKey = "authenticated_user"

func UserFromContext(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userContextKey).(User)
	return u, ok
}

type Handler struct{ service *Service }

func NewHandler(service *Service) http.Handler {
	h := &Handler{service: service}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/auth/register", h.register)
	mux.HandleFunc("POST /v1/individual/register", h.register)
	mux.HandleFunc("POST /v1/auth/login", h.login)
	mux.HandleFunc("POST /v1/auth/refresh", h.refresh)
	mux.HandleFunc("POST /v1/auth/change-password", h.changePassword)
	mux.HandleFunc("POST /v1/auth/password/recovery/request", h.requestPasswordRecovery)
	mux.HandleFunc("POST /v1/auth/password/recovery/complete", h.completePasswordRecovery)
	mux.HandleFunc("GET /v1/auth/me", h.me)
	mux.HandleFunc("PATCH /v1/auth/me", h.updateMe)
	mux.HandleFunc("POST /v1/auth/me/alternate-number", h.setAlternateNumber)
	mux.HandleFunc("GET /v1/auth/sessions", h.listSessions)
	mux.HandleFunc("DELETE /v1/auth/sessions/{sessionID}", h.revokeSession)
	mux.HandleFunc("POST /v1/auth/sessions/revoke-others", h.revokeOtherSessions)
	mux.HandleFunc("POST /v1/auth/logout", h.logout)
	mux.HandleFunc("POST /v1/auth/logout-all", h.logoutAll)
	return mux
}
func requestWithSessionMetadata(r *http.Request) *http.Request {
	ua := r.UserAgent()
	if len(ua) > 512 {
		ua = ua[:512]
	}
	ip := ""
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		ip = host
	} else if net.ParseIP(r.RemoteAddr) != nil {
		ip = r.RemoteAddr
	}
	if len(ip) > 64 {
		ip = ""
	}
	metadata := SessionMetadata{UserAgent: ua, IPAddress: ip}
	return r.WithContext(context.WithValue(r.Context(), sessionMetadataContextKey{}, metadata))
}

func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	r = requestWithSessionMetadata(r)
	var req registrationRequest
	if !decodeRegistrationRequest(w, r, &req) {
		return
	}
	var result Result
	var err error
	if r.URL.Path == "/v1/individual/register" || req.FirstName != "" || req.LastName != "" || req.Gender != "" || req.SecondName != "" || req.ThirdName != "" {
		result, err = h.service.RegisterIndividualWithProfile(r.Context(), req.Phone, req.Password, req.FirstName, req.SecondName, req.ThirdName, req.LastName, req.Gender)
	} else {
		result, err = h.service.RegisterWithPhone(r.Context(), req.Phone, req.Password, req.DisplayName)
	}
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusCreated, map[string]any{
		"user":                  result.User,
		"access_token":          result.Token,
		"token_type":            result.TokenType,
		"expires_at":            result.ExpiresAt,
		"refresh_token":         result.RefreshToken,
		"refresh_expires_at":    result.RefreshExpiresAt,
		"next_step":             "verify_phone",
		"wallet_access_enabled": false,
		"verification": map[string]string{
			"request_otp": "POST /v1/auth/phone/otp",
			"verify_otp":  "POST /v1/auth/phone/verify",
		},
	})
}
func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	r = requestWithSessionMetadata(r)
	var req credentials
	if !decodeCredentials(w, r, &req) {
		return
	}
	var result Result
	var err error
	result, err = h.service.LoginWithPhoneAndPassword(r.Context(), req.Phone, req.Password)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	if result.MFAEnrollmentRequired {
		writeAuthJSON(w, http.StatusAccepted, map[string]any{
			"mfa_enrollment_required": true,
			"access_token":            result.Token,
			"token_type":              result.TokenType,
			"expires_at":              result.ExpiresAt,
			"user":                    result.User,
		})
		return
	}
	if result.MFARequired {
		writeAuthJSON(w, http.StatusAccepted, map[string]any{
			"mfa_required":    true,
			"challenge_id":    result.ChallengeID,
			"delivery_status": result.DeliveryStatus,
			"otp_expires_at":  result.OTPExpiresAt,
			"resend_after":    result.ResendAfter,
		})
		return
	}
	writeAuthJSON(w, http.StatusOK, result)
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

func (h *Handler) refresh(w http.ResponseWriter, r *http.Request) {
	r = requestWithSessionMetadata(r)
	var req refreshRequest
	if !decodeRefreshRequest(w, r, &req) {
		return
	}
	result, err := h.service.Refresh(r.Context(), req.RefreshToken)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, result)
}

func decodeRefreshRequest(w http.ResponseWriter, r *http.Request, dst *refreshRequest) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil || dst.RefreshToken == "" || len(dst.RefreshToken) > 256 {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	return true
}

type passwordRecoveryRequest struct {
	Phone string `json:"phone"`
}
type completePasswordRecoveryRequest struct {
	Phone       string `json:"phone"`
	ChallengeID string `json:"challenge_id"`
	Code        string `json:"code"`
	NewPassword string `json:"new_password"`
}

func (h *Handler) requestPasswordRecovery(w http.ResponseWriter, r *http.Request) {
	var req passwordRecoveryRequest
	if !decodeAuthJSON(w, r, &req, 8<<10) || strings.TrimSpace(req.Phone) == "" || len(req.Phone) > 32 {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	challenge, err := h.service.RequestPasswordRecovery(r.Context(), req.Phone)
	if errors.Is(err, ErrInvalidInput) {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	// Keep the response shape and status identical for existing and unknown accounts.
	// A synthetic challenge ID prevents account enumeration through response fields.
	if challenge.ChallengeID == "" {
		challenge.ChallengeID, err = randomToken(24)
		if err != nil {
			writeAuthJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "recovery service temporarily unavailable"})
			return
		}
		challenge.ExpiresAt = time.Now().UTC().Add(5 * time.Minute)
	}
	writeAuthJSON(w, http.StatusAccepted, map[string]any{
		"challenge_id": challenge.ChallengeID,
		"expires_at":   challenge.ExpiresAt,
		"message":      "If the account is eligible, a verification code has been sent.",
	})
}

func (h *Handler) completePasswordRecovery(w http.ResponseWriter, r *http.Request) {
	var req completePasswordRecoveryRequest
	if !decodeAuthJSON(w, r, &req, 8<<10) || strings.TrimSpace(req.Phone) == "" || len(req.Phone) > 32 ||
		strings.TrimSpace(req.ChallengeID) == "" || len(req.ChallengeID) > 128 || len(req.Code) != 6 ||
		len(req.NewPassword) < 12 || len(req.NewPassword) > 128 {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	if err := h.service.CompletePasswordRecovery(r.Context(), req.ChallengeID, req.Phone, req.Code, req.NewPassword); err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, map[string]string{"status": "password_reset"})
}

func decodeAuthJSON(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return false
	}
	return errors.Is(decoder.Decode(&struct{}{}), io.EOF)
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	token, _, ok := h.authenticatedUser(w, r)
	if !ok {
		return
	}
	var req changePasswordRequest
	if !decodeChangePasswordRequest(w, r, &req) {
		return
	}
	if err := h.service.ChangePassword(r.Context(), token, req.CurrentPassword, req.NewPassword); err != nil {
		writeAuthError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func decodeChangePasswordRequest(w http.ResponseWriter, r *http.Request, dst *changePasswordRequest) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil || dst.CurrentPassword == "" || len(dst.CurrentPassword) > 128 || len(dst.NewPassword) < 12 || len(dst.NewPassword) > 128 {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	return true
}

func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	user, err := h.currentUser(r)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, map[string]User{"user": user})
}

type updateMeRequest struct {
	DisplayName string `json:"display_name"`
}

func (h *Handler) updateMe(w http.ResponseWriter, r *http.Request) {
	token, _, ok := h.authenticatedUser(w, r)
	if !ok {
		return
	}
	var req updateMeRequest
	if !decodeUpdateMeRequest(w, r, &req) {
		return
	}
	user, err := h.service.UpdateDisplayName(r.Context(), token, req.DisplayName)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, map[string]User{"user": user})
}

type setAlternateNumberRequest struct {
	AlternateNumber string `json:"alternate_number"`
}

func (h *Handler) setAlternateNumber(w http.ResponseWriter, r *http.Request) {
	token, _, ok := h.authenticatedUser(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var req setAlternateNumberRequest
	if err := decoder.Decode(&req); err != nil {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	user, err := h.service.SetAlternateNumber(r.Context(), token, req.AlternateNumber)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, map[string]User{"user": user})
}

func decodeRegistrationRequest(w http.ResponseWriter, r *http.Request, dst *registrationRequest) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil || dst.Phone == "" || dst.Password == "" || len(dst.Phone) > 32 || len(dst.DisplayName) > 320 || len(dst.PasswordConfirmation) > 128 || (dst.PasswordConfirmation != "" && dst.PasswordConfirmation != dst.Password) || utf8.RuneCountInString(dst.FirstName) > 80 || utf8.RuneCountInString(dst.SecondName) > 80 || utf8.RuneCountInString(dst.ThirdName) > 80 || utf8.RuneCountInString(dst.LastName) > 80 || len(dst.Gender) > 16 {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	return true
}

func decodeUpdateMeRequest(w http.ResponseWriter, r *http.Request, dst *updateMeRequest) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil || dst.DisplayName == "" || len(dst.DisplayName) > 320 {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	return true
}

func (h *Handler) listSessions(w http.ResponseWriter, r *http.Request) {
	token, ok := bearerToken(r)
	if !ok {
		writeAuthError(w, ErrUnauthenticated)
		return
	}
	sessions, err := h.service.ListSessions(r.Context(), token)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, map[string]any{"sessions": sessions})
}
func (h *Handler) revokeSession(w http.ResponseWriter, r *http.Request) {
	token, ok := bearerToken(r)
	if !ok {
		writeAuthError(w, ErrUnauthenticated)
		return
	}
	if err := h.service.RevokeSession(r.Context(), token, r.PathValue("sessionID")); err != nil {
		writeAuthError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (h *Handler) revokeOtherSessions(w http.ResponseWriter, r *http.Request) {
	token, ok := bearerToken(r)
	if !ok {
		writeAuthError(w, ErrUnauthenticated)
		return
	}
	count, err := h.service.RevokeOtherSessions(r.Context(), token)
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, map[string]int64{"revoked_count": count})
}
func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	token, ok := bearerToken(r)
	if !ok {
		writeAuthError(w, ErrUnauthenticated)
		return
	}
	if err := h.service.Logout(r.Context(), token); err != nil {
		writeAuthError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (h *Handler) logoutAll(w http.ResponseWriter, r *http.Request) {
	token, ok := bearerToken(r)
	if !ok {
		writeAuthError(w, ErrUnauthenticated)
		return
	}
	if err := h.service.LogoutAll(r.Context(), token); err != nil {
		writeAuthError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (h *Handler) currentUser(r *http.Request) (User, error) {
	token, ok := bearerToken(r)
	if !ok || h.service == nil {
		return User{}, ErrUnauthenticated
	}
	return h.service.Authenticate(r.Context(), token)
}

func (h *Handler) authenticatedUser(w http.ResponseWriter, r *http.Request) (string, User, bool) {
	token, ok := bearerToken(r)
	if !ok {
		writeAuthError(w, ErrUnauthenticated)
		return "", User{}, false
	}
	if h.service == nil {
		writeAuthJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "authentication service unavailable"})
		return "", User{}, false
	}
	user, err := h.service.Authenticate(r.Context(), token)
	if err != nil {
		writeAuthError(w, err)
		return "", User{}, false
	}
	return token, user, true
}
func bearerToken(r *http.Request) (string, bool) {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}

type credentials struct {
	Phone    string `json:"phone"`
	Password string `json:"password"`
}
type registrationRequest struct {
	Phone                string `json:"phone"`
	Password             string `json:"password"`
	PasswordConfirmation string `json:"password_confirmation,omitempty"`
	FirstName            string `json:"first_name,omitempty"`
	SecondName           string `json:"second_name,omitempty"`
	ThirdName            string `json:"third_name,omitempty"`
	LastName             string `json:"last_name,omitempty"`
	Gender               string `json:"gender,omitempty"`
	DisplayName          string `json:"display_name,omitempty"`
}

func decodeCredentials(w http.ResponseWriter, r *http.Request, dst *credentials) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil || dst.Phone == "" || len(dst.Phone) > 32 || dst.Password == "" || len(dst.Password) > 128 {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	identifier, err := recipients.NormalizeIdentifier(dst.Phone)
	if err != nil || identifier.Type != recipients.IdentifierMobile {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	return true
}
func writeAuthError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrInvalidInput):
		writeAuthJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
	case errors.Is(err, ErrInvalidCredentials), errors.Is(err, ErrUnauthenticated):
		writeAuthJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
	case errors.Is(err, ErrInvalidMFAChallenge):
		writeAuthJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
	case errors.Is(err, ErrMFARateLimited):
		w.Header().Set("Retry-After", "60")
		writeAuthJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many verification attempts"})
	case errors.Is(err, ErrMFAUnavailable):
		writeAuthJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "phone verification is temporarily unavailable"})
	case errors.Is(err, ErrAlternateNumberAlreadySet), errors.Is(err, ErrAlternateNumberTaken):
		writeAuthJSON(w, http.StatusConflict, map[string]string{"error": "alternate number unavailable or immutable"})
	case errors.Is(err, ErrEmailAlreadyRegistered), errors.Is(err, ErrPhoneAlreadyRegistered):
		writeAuthJSON(w, http.StatusConflict, map[string]string{"error": "account already exists"})
	default:
		writeAuthJSON(w, http.StatusInternalServerError, map[string]string{"error": "request could not be completed"})
	}
}
func writeAuthJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
