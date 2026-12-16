package phoneverification

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/recipients"
)

type Handler struct {
	auth    *auth.Service
	service *Service
}

func NewHandler(authService *auth.Service, service *Service) http.Handler {
	h := &Handler{auth: authService, service: service}
	if authService != nil && service != nil {
		authService.SetPhoneLoginChallengeIssuer(service)
		authService.SetPasswordRecoveryChallengeIssuer(service)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/auth/phone/otp", h.requestOTP)
	mux.HandleFunc("POST /v1/auth/phone/verify", h.verifyOTP)
	mux.HandleFunc("POST /v1/auth/phone/login/otp", h.requestLoginOTP)
	mux.HandleFunc("POST /v1/auth/phone/login/verify", h.verifyLoginOTP)\n\tmux.HandleFunc("POST /v1/auth/phone/preauth/otp", h.requestPreAuthLoginOTP)\n\tmux.HandleFunc("POST /v1/auth/phone/preauth/verify", h.verifyPreAuthLoginOTP)
	return mux
}

type phoneRequest struct {
	Phone string `json:"phone"`
}
type verifyRequest struct {
	Phone       string `json:"phone"`
	Code        string `json:"code"`
	ChallengeID string `json:"challenge_id"`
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
	if body.ChallengeID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	if err := h.service.Verify(r.Context(), body.ChallengeID, user.ID, body.Phone, body.Code); err != nil {
		writePhoneError(w, err)
		return
	}
	identifier, _ := recipients.NormalizeIdentifier(body.Phone)
	writeJSON(w, http.StatusOK, map[string]string{"status": "verified", "phone_e164": identifier.Value})
}
func (h *Handler) requestLoginOTP(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusGone, map[string]string{"error": "use password login to start phone verification"})
}

func (h *Handler) verifyLoginOTP(w http.ResponseWriter, r *http.Request) {
	r = r.WithContext(auth.WithSessionMetadata(r.Context(), r.UserAgent(), r.RemoteAddr))
	if h.service == nil || h.auth == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "phone login unavailable"})
		return
	}
	var body verifyRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	if body.ChallengeID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	result, err := h.auth.CompletePhoneLogin(r.Context(), body.ChallengeID, body.Phone, body.Code)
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
	user, err := h.auth.AuthenticateForPhoneVerification(r.Context(), parts[1])
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	eligibleCustomer := user.Role == "customer" && (user.Status == "active" || user.Status == "pending_verification")
	eligibleStaffEnrollment := isStaffEnrollmentRole(user.Role) && user.Status == "pending_verification"
	if !eligibleCustomer && !eligibleStaffEnrollment {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "phone enrollment is not available for this account"})
		return auth.User{}, false
	}
	return user, true
}
func isStaffEnrollmentRole(role string) bool {
	switch role {
	case "merchant", "agent", "operations", "admin":
		return true
	default:
		return false
	}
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
	case errors.Is(err, auth.ErrInvalidCredentials), errors.Is(err, auth.ErrInvalidMFAChallenge):
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid credentials"})
	case errors.Is(err, ErrInvalidPhone), errors.Is(err, ErrInvalidCode):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid phone or verification code"})
	case errors.Is(err, ErrRateLimited):
		w.Header().Set("Retry-After", "60")
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "verification rate limit exceeded"})
	case errors.Is(err, ErrPhoneAlreadyInUse):
		writeJSON(w, http.StatusConflict, map[string]string{"error": "phone number is already associated with another account"})
	default:
		log.Printf("phone verification request failed: %T: %v", err, err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "WhatsApp verification is temporarily unavailable"})
	}
}
func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}


// requestPreAuthLoginOTP is intentionally unauthenticated. It never looks up
// whether the phone belongs to an account and returns one uniform response.
func (h *Handler) requestPreAuthLoginOTP(w http.ResponseWriter, r *http.Request) {
	if h.service == nil {
		writeJSON(w,http.StatusServiceUnavailable,map[string]string{"error":"phone login unavailable"})
		return
	}
	var body phoneRequest
	if !decodeJSON(w,r,&body) { return }
	result,err:=h.service.RequestPreAuthLogin(r.Context(),body.Phone)
	if err!=nil { writePhoneError(w,err); return }
	writeJSON(w,http.StatusAccepted,result)
}

// verifyPreAuthLoginOTP consumes a pre-auth challenge before resolving the
// phone. Unknown numbers receive only a restricted onboarding continuation.
func (h *Handler) verifyPreAuthLoginOTP(w http.ResponseWriter, r *http.Request) {
	if h.service==nil || h.auth==nil {
		writeJSON(w,http.StatusServiceUnavailable,map[string]string{"error":"phone login unavailable"})
		return
	}
	r=r.WithContext(auth.WithSessionMetadata(r.Context(),r.UserAgent(),r.RemoteAddr))
	var body verifyRequest
	if !decodeJSON(w,r,&body) { return }
	if strings.TrimSpace(body.ChallengeID)=="" {
		writeJSON(w,http.StatusBadRequest,map[string]string{"error":"invalid request"})
		return
	}
	phone,err:=h.service.VerifyPreAuthLogin(r.Context(),body.ChallengeID,body.Phone,body.Code)
	if err!=nil { writePhoneError(w,err); return }
	result,err:=h.auth.CompletePreAuthPhoneLogin(r.Context(),phone)
	if err!=nil { writePhoneError(w,err); return }
	writeJSON(w,http.StatusOK,result)
}
