package testingapi

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
)

type handler struct {
	token string
}

func NewHandler(enabled bool, token string) http.Handler {
	mux := http.NewServeMux()
	if enabled && len(token) >= 32 {
		h := handler{token: token}
		mux.HandleFunc("GET /v1/testing/demo", h.serve)
	}
	return mux
}

func (h handler) serve(w http.ResponseWriter, r *http.Request) {
	supplied := r.Header.Get("X-Testing-Token")
	if len(supplied) != len(h.token) || subtle.ConstantTimeCompare([]byte(supplied), []byte(h.token)) != 1 {
		write(w, http.StatusUnauthorized, map[string]string{"error": "testing authorization required"})
		return
	}
	write(w, http.StatusOK, map[string]any{
		"environment": "development",
		"fixtures": map[string]any{
			"registration":       map[string]any{"method": "POST", "path": "/v1/auth/register", "example": map[string]string{"phone": "777000001", "display_name": "Demo Customer"}},
			"login":              map[string]any{"method": "POST", "path": "/v1/auth/login", "example": map[string]string{"phone": "777000001"}},
			"phone_verification": map[string]any{"method": "POST", "path": "/v1/auth/phone/otp", "example": map[string]string{"phone": "777000001"}},
		},
		"note": "Example phone values are fixtures, not pre-created accounts. Demo OTP remains configured separately.",
	})
}

func write(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
