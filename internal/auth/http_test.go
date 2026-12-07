package auth

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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
