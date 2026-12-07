package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRegisterEndpointCreatesCustomerAndReturnsNoPasswordHash(t *testing.T) {
	svc := NewService(newMemoryStore(), testClock{time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)})
	handler := NewHandler(svc)
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/register", bytes.NewBufferString(`{"email":"new@example.com","password":"a-long-password-123"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var result Result
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.User.Role != "customer" || result.Token == "" {
		t.Fatalf("unexpected registration result: %+v", result)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("password_hash")) || bytes.Contains(rec.Body.Bytes(), []byte("argon2")) {
		t.Fatal("response must never disclose password hash")
	}
}
func TestRegisterEndpointRejectsClientSuppliedRole(t *testing.T) {
	handler := NewHandler(NewService(newMemoryStore(), nil))
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/register", bytes.NewBufferString(`{"email":"new@example.com","password":"a-long-password-123","role":"admin"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", rec.Code)
	}
}
func TestMeEndpointRequiresBearerAndReturnsAuthenticatedUser(t *testing.T) {
	store := newMemoryStore()
	svc := NewService(store, nil)
	created, err := svc.Register(t.Context(), "me@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(svc)
	unauth := httptest.NewRecorder()
	handler.ServeHTTP(unauth, httptest.NewRequest(http.MethodGet, "/v1/auth/me", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauth.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+created.Token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestAlternateNumberEndpointRequiresAuthAndIsOneTime(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Now().UTC()})
	created, err := service.Register(t.Context(), "alias-http@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	h := NewHandler(service)
	unauth := httptest.NewRecorder()
	h.ServeHTTP(unauth, httptest.NewRequest(http.MethodPost, "/v1/auth/me/alternate-number", bytes.NewBufferString(`{"alternate_number":"1234567890"}`)))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauth.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/me/alternate-number", bytes.NewBufferString(`{"alternate_number":"1234567890"}`))
	req.Header.Set("Authorization", "Bearer "+created.Token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"alternate_number":"1234567890"`) {
		t.Fatalf("expected saved alias, got %d: %s", res.Code, res.Body.String())
	}
	req = httptest.NewRequest(http.MethodPost, "/v1/auth/me/alternate-number", bytes.NewBufferString(`{"alternate_number":"0987654321"}`))
	req.Header.Set("Authorization", "Bearer "+created.Token)
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusConflict {
		t.Fatalf("expected 409 for immutable alias, got %d: %s", res.Code, res.Body.String())
	}
}

func TestRefreshEndpointRotatesTokens(t *testing.T) {
	service := NewService(newMemoryStore(), testClock{time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)})
	initial, err := service.Register(t.Context(), "refresh-http@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(service)
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/refresh", bytes.NewBufferString(`{"refresh_token":"`+initial.RefreshToken+`"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", response.Code, response.Body.String())
	}
	var result Result
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Token == "" || result.RefreshToken == "" || result.Token == initial.Token || result.RefreshToken == initial.RefreshToken {
		t.Fatalf("expected rotated credentials, got %+v", result)
	}
}

func TestChangePasswordEndpointRequiresBearerAndRevokesSession(t *testing.T) {
	service := NewService(newMemoryStore(), testClock{time.Now().UTC()})
	initial, err := service.Register(t.Context(), "password-http@example.com", "old-password-123")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(service)
	unauthorized := httptest.NewRecorder()
	handler.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodPost, "/v1/auth/change-password", bytes.NewBufferString(`{"current_password":"old-password-123","new_password":"new-password-456"}`)))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauthorized.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/change-password", bytes.NewBufferString(`{"current_password":"old-password-123","new_password":"new-password-456"}`))
	req.Header.Set("Authorization", "Bearer "+initial.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", response.Code, response.Body.String())
	}
	if _, err := service.Authenticate(t.Context(), initial.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("old session should be revoked: %v", err)
	}
}

func TestRegisterAcceptsDisplayNameAndMeCanUpdateIt(t *testing.T) {
	service := NewService(newMemoryStore(), testClock{time.Now().UTC()})
	handler := NewHandler(service)
	register := httptest.NewRequest(http.MethodPost, "/v1/auth/register", bytes.NewBufferString(`{"email":"profile-http@example.com","password":"long-password-123","display_name":"Customer One"}`))
	registered := httptest.NewRecorder()
	handler.ServeHTTP(registered, register)
	if registered.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", registered.Code, registered.Body.String())
	}
	var result Result
	if err := json.Unmarshal(registered.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.User.DisplayName != "Customer One" {
		t.Fatalf("display name missing from registration response: %+v", result.User)
	}
	update := httptest.NewRequest(http.MethodPatch, "/v1/auth/me", bytes.NewBufferString(`{"display_name":"Customer Two"}`))
	update.Header.Set("Authorization", "Bearer "+result.Token)
	updated := httptest.NewRecorder()
	handler.ServeHTTP(updated, update)
	if updated.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", updated.Code, updated.Body.String())
	}
	var userEnvelope struct {
		User User `json:"user"`
	}
	if err := json.Unmarshal(updated.Body.Bytes(), &userEnvelope); err != nil {
		t.Fatal(err)
	}
	if userEnvelope.User.DisplayName != "Customer Two" {
		t.Fatalf("profile update did not persist: %+v", userEnvelope.User)
	}
}

func TestProfileUpdateRequiresAuthenticationAndStrictBody(t *testing.T) {
	handler := NewHandler(NewService(newMemoryStore(), nil))
	unauthorized := httptest.NewRequest(http.MethodPatch, "/v1/auth/me", bytes.NewBufferString(`{"display_name":"Valid Customer"}`))
	unauthorizedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unauthorizedResponse, unauthorized)
	if unauthorizedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("expected unauthenticated profile update to return 401, got %d", unauthorizedResponse.Code)
	}
	for _, body := range []string{`{"display_name":"Valid Customer","role":"admin"}`, `{"display_name":"Valid Customer"} {"extra":true}`} {
		req := httptest.NewRequest(http.MethodPatch, "/v1/auth/me", bytes.NewBufferString(body))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d for %s", response.Code, body)
		}
	}
}

func TestLoginRejectsMissingAndOversizedCredentialsAsBadRequest(t *testing.T) {
	handler := NewHandler(NewService(newMemoryStore(), nil))
	for _, body := range []string{
		`{}`,
		`{"email":"user@example.com"}`,
		`{"password":"long-password-123"}`,
		`{"email":"user@example.com","password":"` + strings.Repeat("x", 129) + `"}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/auth/login", bytes.NewBufferString(body))
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for invalid credential shape, got %d: %s", response.Code, response.Body.String())
		}
	}
}

func TestPhoneRegisterAndPasswordLoginEndpoints(t *testing.T) {
	store := newMemoryStore()
	handler := NewHandler(NewService(store, testClock{time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)}))
	register := httptest.NewRequest(http.MethodPost, "/v1/auth/register", bytes.NewBufferString(`{"phone":"777454765","password":"a-long-password-123","display_name":"Phone Customer"}`))
	registered := httptest.NewRecorder()
	handler.ServeHTTP(registered, register)
	if registered.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", registered.Code, registered.Body.String())
	}
	var created Result
	if err := json.Unmarshal(registered.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.User.PhoneE164 != "+967777454765" || created.User.Email != "" || created.Token == "" {
		t.Fatalf("unexpected phone registration: %+v", created.User)
	}

	verified := time.Now().UTC()
	user := store.usersByPhone[created.User.PhoneE164]
	user.PhoneVerifiedAt = &verified
	store.usersByPhone[created.User.PhoneE164] = user
	store.usersByEmail[""] = user
	login := httptest.NewRequest(http.MethodPost, "/v1/auth/login", bytes.NewBufferString(`{"phone":"777454765","password":"a-long-password-123"}`))
	loggedIn := httptest.NewRecorder()
	handler.ServeHTTP(loggedIn, login)
	if loggedIn.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", loggedIn.Code, loggedIn.Body.String())
	}
	var result Result
	if err := json.Unmarshal(loggedIn.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Token == "" || result.RefreshToken == "" || result.User.PhoneE164 != "+967777454765" {
		t.Fatalf("unexpected phone login result: %+v", result)
	}
}
