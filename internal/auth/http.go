package auth

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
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
	mux.HandleFunc("POST /v1/auth/login", h.login)
	mux.HandleFunc("POST /v1/auth/refresh", h.refresh)
	mux.HandleFunc("POST /v1/auth/change-password", h.changePassword)
	mux.HandleFunc("GET /v1/auth/me", h.me)
	mux.HandleFunc("PATCH /v1/auth/me", h.updateMe)
	mux.HandleFunc("POST /v1/auth/me/alternate-number", h.setAlternateNumber)
	mux.HandleFunc("POST /v1/auth/logout", h.logout)
	return mux
}
func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	var req registrationRequest
	if !decodeRegistrationRequest(w, r, &req) {
		return
	}
	var result Result
	var err error
	if req.Phone != "" {
		result, err = h.service.RegisterWithPhone(r.Context(), req.Phone, req.Password, req.DisplayName)
	} else {
		result, err = h.service.RegisterWithName(r.Context(), req.Email, req.Password, req.DisplayName)
	}
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusCreated, result)
}
func (h *Handler) login(w http.ResponseWriter, r *http.Request) {
	var req credentials
	if !decodeCredentials(w, r, &req) {
		return
	}
	var result Result
	var err error
	if req.Phone != "" {
		result, err = h.service.LoginWithPhoneAndPassword(r.Context(), req.Phone, req.Password)
	} else {
		result, err = h.service.Login(r.Context(), req.Email, req.Password)
	}
	if err != nil {
		writeAuthError(w, err)
		return
	}
	writeAuthJSON(w, http.StatusOK, result)
}

type refreshRequest struct {
	RefreshToken string `json:"refresh_token"`
}

func (h *Handler) refresh(w http.ResponseWriter, r *http.Request) {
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
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return false
	}
	return true
}

type changePasswordRequest struct {
	CurrentPassword string `json:"current_password"`
	NewPassword     string `json:"new_password"`
}

func (h *Handler) changePassword(w http.ResponseWriter, r *http.Request) {
	var req changePasswordRequest
	if !decodeChangePasswordRequest(w, r, &req) {
		return
	}
	token, ok := bearerToken(r)
	if !ok {
		writeAuthError(w, ErrUnauthenticated)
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
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		http.Error(w, "invalid request body", http.StatusBadRequest)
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
	var req updateMeRequest
	if !decodeUpdateMeRequest(w, r, &req) {
		return
	}
	token, ok := bearerToken(r)
	if !ok {
		writeAuthError(w, ErrUnauthenticated)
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
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var req setAlternateNumberRequest
	if err := decoder.Decode(&req); err != nil {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return
	}
	token, ok := bearerToken(r)
	if !ok {
		writeAuthError(w, ErrUnauthenticated)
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
	if err := decoder.Decode(dst); err != nil || (dst.Email == "" && dst.Phone == "") || (dst.Email != "" && dst.Phone != "") || dst.Password == "" || len(dst.DisplayName) > 320 {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return false
	}
	return true
}

func decodeUpdateMeRequest(w http.ResponseWriter, r *http.Request, dst *updateMeRequest) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil || dst.DisplayName == "" || len(dst.DisplayName) > 320 {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return false
	}
	return true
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
func (h *Handler) currentUser(r *http.Request) (User, error) {
	token, ok := bearerToken(r)
	if !ok {
		return User{}, ErrUnauthenticated
	}
	return h.service.Authenticate(r.Context(), token)
}
func bearerToken(r *http.Request) (string, bool) {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
		return "", false
	}
	return parts[1], true
}

type credentials struct {
	Email    string `json:"email"`
	Phone    string `json:"phone"`
	Password string `json:"password"`
}
type registrationRequest struct {
	Email       string `json:"email"`
	Phone       string `json:"phone"`
	Password    string `json:"password"`
	DisplayName string `json:"display_name"`
}

func decodeCredentials(w http.ResponseWriter, r *http.Request, dst *credentials) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil || (dst.Email == "" && dst.Phone == "") || (dst.Email != "" && dst.Phone != "") || len(dst.Email) > 254 || len(dst.Phone) > 32 || dst.Password == "" || len(dst.Password) > 128 {
		http.Error(w, "invalid request body", http.StatusBadRequest)
		return false
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		http.Error(w, "invalid request body", http.StatusBadRequest)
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
