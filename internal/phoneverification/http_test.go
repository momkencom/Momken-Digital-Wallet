package phoneverification

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type authStore struct {
	user     auth.User
	sessions map[string]auth.Session
}

func (s *authStore) CreateUserWithSession(_ context.Context, u auth.User, session auth.Session) (auth.User, error) {
	u.AccountNumber = "100000000001"
	s.user = u
	s.sessions[session.TokenHash] = session
	return u, nil
}
func (s *authStore) UserByEmail(context.Context, string) (auth.User, error) { return s.user, nil }
func (s *authStore) UserByPhone(_ context.Context, phone string) (auth.User, error) {
	if s.user.PhoneE164 != phone {
		return auth.User{}, auth.ErrInvalidCredentials
	}
	return s.user, nil
}
func (s *authStore) UserByID(context.Context, string) (auth.User, error) { return s.user, nil }
func (s *authStore) CreateSessionWithAudit(_ context.Context, session auth.Session, _, _ string) error {
	s.sessions[session.TokenHash] = session
	return nil
}
func (s *authStore) SessionByTokenHash(_ context.Context, hash string) (auth.Session, error) {
	v, ok := s.sessions[hash]
	if !ok {
		return auth.Session{}, auth.ErrUnauthenticated
	}
	return v, nil
}
func (s *authStore) RevokeSessionWithAudit(context.Context, string, string) error { return nil }

func TestPhoneOTPHTTPRequiresBearerAndNeverReturnsCode(t *testing.T) {
	authDB := &authStore{sessions: map[string]auth.Session{}}
	authService := auth.NewService(authDB, nil)
	login, err := authService.Register(context.Background(), "phone-user@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store := &fakeStore{}
	sender := &fakeSender{messageID: "wa-otp-1"}
	service := NewService(store, sender, []byte("0123456789abcdef0123456789abcdef"), nil)
	handler := NewHandler(authService, service)
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/otp", strings.NewReader(`{"phone":"712345678"}`))
	request.Header.Set("Authorization", "Bearer "+login.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d %s", response.Code, response.Body.String())
	}
	var payload map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if _, ok := payload["code"]; ok {
		t.Fatal("OTP must not be returned by the HTTP API")
	}
	verify := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/verify", strings.NewReader(`{"phone":"712345678","code":"`+sender.code+`"}`))
	verify.Header.Set("Authorization", "Bearer "+login.Token)
	verifyResponse := httptest.NewRecorder()
	handler.ServeHTTP(verifyResponse, verify)
	if verifyResponse.Code != http.StatusOK {
		t.Fatalf("expected verified 200, got %d %s", verifyResponse.Code, verifyResponse.Body.String())
	}
}

func TestPhoneOTPHTTPRejectsUnauthenticatedRequests(t *testing.T) {
	handler := NewHandler(auth.NewService(&authStore{sessions: map[string]auth.Session{}}, nil), NewService(&fakeStore{}, &fakeSender{}, []byte("0123456789abcdef0123456789abcdef"), nil))
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/otp", strings.NewReader(`{"phone":"712345678"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", response.Code)
	}
}

func TestPhoneVerificationEndpointsRequireCustomerRole(t *testing.T) {
	authDB := &authStore{sessions: map[string]auth.Session{}}
	authService := auth.NewService(authDB, nil)
	login, err := authService.Register(context.Background(), "staff-phone@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	authDB.user.Role = "operations"
	service := NewService(&fakeStore{}, &fakeSender{messageID: "wa-staff"}, []byte("0123456789abcdef0123456789abcdef"), nil)
	handler := NewHandler(authService, service)
	for _, target := range []struct{ path, body string }{
		{"/v1/auth/phone/otp", `{"phone":"712345678"}`},
		{"/v1/auth/phone/verify", `{"phone":"712345678","code":"123456"}`},
	} {
		req := httptest.NewRequest(http.MethodPost, target.path, strings.NewReader(target.body))
		req.Header.Set("Authorization", "Bearer "+login.Token)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if res.Code != http.StatusForbidden {
			t.Fatalf("%s: expected 403, got %d %s", target.path, res.Code, res.Body.String())
		}
	}
}

func TestPhoneVerificationHandlerFailsClosedWhenDependenciesAreMissing(t *testing.T) {
	for _, target := range []string{"/v1/auth/phone/otp", "/v1/auth/phone/verify"} {
		req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(`{"phone":"712345678","code":"123456"}`))
		res := httptest.NewRecorder()
		NewHandler(nil, nil).ServeHTTP(res, req)
		if res.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s: expected 503, got %d %s", target, res.Code, res.Body.String())
		}
	}
}

func TestPhoneOTPLoginDoesNotRequireExistingBearerOrPassword(t *testing.T) {
	verifiedAt := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	authDB := &authStore{user: auth.User{ID: "otp-customer", Email: "otp@example.com", PhoneE164: "+967777454765", PhoneVerifiedAt: &verifiedAt, Role: "customer", Status: "active"}, sessions: map[string]auth.Session{}}
	authService := auth.NewService(authDB, nil)
	store := &fakeStore{}
	sender := &fakeSender{messageID: "login-otp"}
	phoneService := NewService(store, sender, []byte("0123456789abcdef0123456789abcdef"), nil)
	handler := NewHandler(authService, phoneService)
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/login/otp", strings.NewReader(`{"phone":"777454765"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("request OTP: %d %s", response.Code, response.Body.String())
	}
	if strings.Contains(response.Body.String(), "challenge_id") {
		t.Fatal("login OTP response must not expose account-specific challenge identifiers")
	}
	verify := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/login/verify", strings.NewReader(`{"phone":"777454765","code":"`+sender.code+`"}`))
	verified := httptest.NewRecorder()
	handler.ServeHTTP(verified, verify)
	if verified.Code != http.StatusOK {
		t.Fatalf("verify OTP: %d %s", verified.Code, verified.Body.String())
	}
	var result auth.Result
	if err := json.Unmarshal(verified.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	remaining := time.Until(result.ExpiresAt)
	if result.Token == "" || result.RefreshToken != "" || remaining < 4*time.Minute+50*time.Second || remaining > 5*time.Minute {
		t.Fatalf("unexpected OTP session: %+v", result)
	}
	if result.User.ID != "otp-customer" {
		t.Fatalf("wrong user: %+v", result.User)
	}
}

func TestPhoneOTPLoginRequestDoesNotRevealUnknownAccount(t *testing.T) {
	authDB := &authStore{sessions: map[string]auth.Session{}}
	handler := NewHandler(auth.NewService(authDB, nil), NewService(&fakeStore{}, &fakeSender{}, []byte("0123456789abcdef0123456789abcdef"), nil))
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/login/otp", strings.NewReader(`{"phone":"777454765"}`))
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusAccepted {
		t.Fatalf("expected generic 202, got %d %s", res.Code, res.Body.String())
	}
	if strings.Contains(res.Body.String(), "challenge_id") || strings.Contains(res.Body.String(), "not found") {
		t.Fatalf("account existence leaked: %s", res.Body.String())
	}
}
