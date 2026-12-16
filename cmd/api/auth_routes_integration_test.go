package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/phoneverification"
)

type routeAuthStore struct {
	users    map[string]auth.User
	sessions map[string]auth.Session
}

func newRouteAuthStore() *routeAuthStore {
	return &routeAuthStore{users: map[string]auth.User{}, sessions: map[string]auth.Session{}}
}
func (s *routeAuthStore) CreateUserWithSession(_ context.Context, user auth.User, session auth.Session) (auth.User, error) {
	s.users[user.ID] = user
	s.sessions[session.TokenHash] = session
	return user, nil
}
func (s *routeAuthStore) CreatePhoneUserWithSession(_ context.Context, user auth.User, session auth.Session) (auth.User, error) {
	s.users[user.ID] = user
	s.sessions[session.TokenHash] = session
	return user, nil
}
func (s *routeAuthStore) CreateProvisionalPhoneUser(_ context.Context, user auth.User, _, _ string, _, _ time.Time) (auth.User, error) {
	s.users[user.ID] = user
	return user, nil
}
func (s *routeAuthStore) RefreshProvisionalPhoneContinuation(_ context.Context,userID,phone,_,_ string,_,_ time.Time)error{
	user,ok:=s.users[userID]
	if !ok || user.PhoneE164!=phone || user.Status!="pending_verification" {return auth.ErrUnauthenticated}
	return nil
}
func (s *routeAuthStore) UserByID(_ context.Context, id string) (auth.User, error) {
	return s.users[id], nil
}
func (s *routeAuthStore) CreateSessionWithAudit(_ context.Context, session auth.Session, _, _ string) error {
	s.sessions[session.TokenHash] = session
	return nil
}
func (s *routeAuthStore) SessionByTokenHash(_ context.Context, hash string) (auth.Session, error) {
	if session, ok := s.sessions[hash]; ok {
		return session, nil
	}
	return auth.Session{}, auth.ErrUnauthenticated
}
func (s *routeAuthStore) RevokeSessionWithAudit(_ context.Context, hash, _ string) error {
	delete(s.sessions, hash)
	return nil
}

type routePhoneStore struct{ challenge phoneverification.Challenge }

func (s *routePhoneStore) CreateChallenge(_ context.Context, challenge phoneverification.Challenge) error {
	s.challenge = challenge
	return nil
}
func (s *routePhoneStore) MarkAccepted(context.Context, string, string) error { return nil }
func (s *routePhoneStore) MarkFailed(context.Context, string) error           { return nil }
func (s *routePhoneStore) MarkUnknown(context.Context, string, string) error  { return nil }
func (s *routePhoneStore) VerifyChallenge(context.Context, string, string, string, string, string, time.Time) error {
	return nil
}

type routePhoneSender struct{ sent bool }

func (s *routePhoneSender) SendOTP(context.Context, string, string) (string, error) {
	s.sent = true
	return "test-provider-message", nil
}

func TestProductionAuthRouteRegistrationDispatchesThroughMux(t *testing.T) {
	store := newRouteAuthStore()
	authService := auth.NewService(store, nil)
	phoneStore, phoneSender := &routePhoneStore{}, &routePhoneSender{}
	phoneService := phoneverification.NewService(phoneStore, phoneSender, []byte(strings.Repeat("s", 32)), nil)
	mux := http.NewServeMux()
	registerAuthRoutes(mux, authService, phoneService)

	register := httptest.NewRequest(http.MethodPost, "/v1/auth/register", strings.NewReader(`{"phone":"777454765","password":"a-long-password-123","display_name":"Mux Test"}`))
	registered := httptest.NewRecorder()
	mux.ServeHTTP(registered, register)
	if registered.Code != http.StatusCreated {
		t.Fatalf("register: expected 201, got %d: %s", registered.Code, registered.Body.String())
	}
	var result auth.Result
	if err := json.Unmarshal(registered.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.Token == "" || result.User.ID == "" {
		t.Fatalf("registration response missing session or user: %+v", result)
	}

	unauthorized := httptest.NewRecorder()
	mux.ServeHTTP(unauthorized, httptest.NewRequest(http.MethodPost, "/v1/auth/phone/otp", strings.NewReader(`{"phone":"777454765"}`)))
	if unauthorized.Code != http.StatusUnauthorized {
		t.Fatalf("phone OTP without bearer: expected 401, got %d", unauthorized.Code)
	}

	request := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/otp", strings.NewReader(`{"phone":"777454765"}`))
	request.Header.Set("Authorization", "Bearer "+result.Token)
	response := httptest.NewRecorder()
	mux.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("phone OTP with bearer: expected 202, got %d: %s", response.Code, response.Body.String())
	}
	if !phoneSender.sent || phoneStore.challenge.ID == "" {
		t.Fatal("phone verification route did not reach the injected test sender and store")
	}
	if strings.Contains(response.Body.String(), phoneStore.challenge.CodeHash) || strings.Contains(response.Body.String(), "code") {
		t.Fatalf("OTP response must not expose a verification code or hash: %s", response.Body.String())
	}
}
