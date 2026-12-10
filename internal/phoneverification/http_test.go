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
func (s *authStore) CreatePhoneUserWithSession(_ context.Context, u auth.User, session auth.Session) (auth.User, error) {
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
	verify := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/verify", strings.NewReader(`{"phone":"712345678","code":"`+sender.code+`","challenge_id":"`+store.challenge.ID+`"}`))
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

func TestPendingPhoneRegistrationCanOnlyUseVerificationEndpoints(t *testing.T) {
	authDB := &authStore{sessions: map[string]auth.Session{}}
	authService := auth.NewService(authDB, nil)
	registered, err := authService.RegisterWithPhone(context.Background(), "777454765", "a-long-password-123", "Pending Customer")
	if err != nil {
		t.Fatal(err)
	}
	if registered.User.Status != "pending_verification" {
		t.Fatalf("expected pending account, got %q", registered.User.Status)
	}
	store := &fakeStore{}
	sender := &fakeSender{messageID: "pending-phone-otp"}
	phoneService := NewService(store, sender, []byte("0123456789abcdef0123456789abcdef"), nil)
	handler := NewHandler(authService, phoneService)

	request := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/otp", strings.NewReader("{\"phone\":\"777454765\"}"))
	request.Header.Set("Authorization", "Bearer "+registered.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("pending user should request verification OTP: %d %s", response.Code, response.Body.String())
	}

	if _, err := authService.Authenticate(context.Background(), registered.Token); err == nil {
		t.Fatal("pending registration token must not authorize ordinary protected APIs")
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

func TestLegacyLoginEndpointIsRetired(t *testing.T) {
	store := &fakeStore{}
	sender := &fakeSender{messageID: "login-otp"}
	service := NewService(store, sender, []byte("0123456789abcdef0123456789abcdef"), nil)
	handler := NewHandler(auth.NewService(&authStore{sessions: map[string]auth.Session{}}, nil), service)
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/login/otp", strings.NewReader(`{"phone":"777454765"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusGone {
		t.Fatalf("legacy login route must be retired, got %d %s", response.Code, response.Body.String())
	}
	if sender.code != "" || store.challenge.ID != "" {
		t.Fatal("legacy endpoint must not issue a challenge")
	}
}

func TestPhoneLoginVerificationRequiresLoginPurposeAndIssuesRefreshSession(t *testing.T) {
	verifiedAt := time.Now().UTC()
	for _, purpose := range []string{PurposeLogin, PurposePhoneVerification} {
		t.Run(purpose, func(t *testing.T) {
			authDB := &authStore{user: auth.User{ID: "mfa-customer", PhoneE164: "+967777454765", PhoneVerifiedAt: &verifiedAt, Role: "customer", Status: "active"}, sessions: map[string]auth.Session{}}
			authService := auth.NewService(authDB, nil)
			store := &fakeStore{challenge: Challenge{ID: "challenge-mfa-1", Purpose: purpose, Status: StatusAccepted}}
			phoneService := NewService(store, &fakeSender{}, []byte("0123456789abcdef0123456789abcdef"), nil)
			handler := NewHandler(authService, phoneService)
			body := "{\"challenge_id\":\"challenge-mfa-1\",\"phone\":\"777454765\",\"code\":\"123456\"}"
			request := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/login/verify", strings.NewReader(body))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if purpose != PurposeLogin {
				if response.Code != http.StatusUnauthorized || len(authDB.sessions) != 0 {
					t.Fatalf("phone verification OTP must not authenticate login: %d %s", response.Code, response.Body.String())
				}
				return
			}
			if response.Code != http.StatusOK {
				t.Fatalf("valid login OTP rejected: %d %s", response.Code, response.Body.String())
			}
			var result auth.Result
			if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
			if result.Token == "" || result.RefreshToken == "" || result.User.ID != "mfa-customer" || len(authDB.sessions) != 1 {
				t.Fatalf("expected full authenticated session after OTP: %+v", result)
			}
		})
	}
}

func TestPhoneOTPLoginRequestDoesNotRevealUnknownAccount(t *testing.T) {
	authDB := &authStore{sessions: map[string]auth.Session{}}
	handler := NewHandler(auth.NewService(authDB, nil), NewService(&fakeStore{}, &fakeSender{}, []byte("0123456789abcdef0123456789abcdef"), nil))
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/login/otp", strings.NewReader(`{"phone":"777454765"}`))
	res := httptest.NewRecorder()
	handler.ServeHTTP(res, req)
	if res.Code != http.StatusGone {
		t.Fatalf("expected retired login OTP route, got %d %s", res.Code, res.Body.String())
	}
	if strings.Contains(res.Body.String(), "challenge_id") || strings.Contains(res.Body.String(), "not found") {
		t.Fatalf("account existence leaked: %s", res.Body.String())
	}
}

func TestPhonePasswordAndOTPCompleteMFAFlow(t *testing.T) {
	verifiedAt := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	passwordHash, err := auth.HashPassword("Fintech-test-passphrase-2026")
	if err != nil {
		t.Fatal(err)
	}
	authDB := &authStore{
		user: auth.User{
			ID: "mfa-customer", Email: "mfa@example.com", PhoneE164: "+967777454765",
			PhoneVerifiedAt: &verifiedAt, PasswordHash: passwordHash, Role: "customer", Status: "active",
		},
		sessions: map[string]auth.Session{},
	}
	authService := auth.NewService(authDB, nil)
	store := &fakeStore{}
	sender := &fakeSender{messageID: "mfa-provider-message"}
	phoneService := NewService(store, sender, []byte("0123456789abcdef0123456789abcdef"), nil)
	phoneHandler := NewHandler(authService, phoneService)
	mux := http.NewServeMux()
	mux.Handle("/v1/auth/phone/", phoneHandler)
	mux.Handle("/v1/auth/", auth.NewHandler(authService))

	login := httptest.NewRequest(http.MethodPost, "/v1/auth/login", strings.NewReader(`{"phone":"777454765","password":"Fintech-test-passphrase-2026"}`))
	loginResponse := httptest.NewRecorder()
	mux.ServeHTTP(loginResponse, login)
	if loginResponse.Code != http.StatusAccepted {
		t.Fatalf("password step must return 202 MFA challenge, got %d %s", loginResponse.Code, loginResponse.Body.String())
	}
	var challenge auth.Result
	if err := json.Unmarshal(loginResponse.Body.Bytes(), &challenge); err != nil {
		t.Fatal(err)
	}
	if !challenge.MFARequired || challenge.ChallengeID == "" || challenge.Token != "" || challenge.RefreshToken != "" {
		t.Fatalf("password step must not issue credentials: %+v", challenge)
	}
	if store.challenge.ID != challenge.ChallengeID || store.challenge.Purpose != PurposeLogin || sender.code == "" {
		t.Fatal("login OTP was not bound to the password-authenticated challenge")
	}

	verify := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/login/verify", strings.NewReader(
		`{"phone":"777454765","code":"`+sender.code+`","challenge_id":"`+challenge.ChallengeID+`"}`,
	))
	verifyResponse := httptest.NewRecorder()
	mux.ServeHTTP(verifyResponse, verify)
	if verifyResponse.Code != http.StatusOK {
		t.Fatalf("second factor should complete login, got %d %s", verifyResponse.Code, verifyResponse.Body.String())
	}
	var session auth.Result
	if err := json.Unmarshal(verifyResponse.Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if session.Token == "" || session.RefreshToken == "" || session.MFARequired || session.User.ID != authDB.user.ID {
		t.Fatalf("MFA completion returned invalid session: %+v", session)
	}
	if _, err := authService.Authenticate(context.Background(), session.Token); err != nil {
		t.Fatalf("issued access token should authenticate: %v", err)
	}
}

func TestPendingPhoneRegistrationCanOnlyUsePhoneVerificationEndpoints(t *testing.T) {
	authDB := &authStore{sessions: map[string]auth.Session{}}
	authService := auth.NewService(authDB, nil)
	registered, err := authService.RegisterWithPhone(context.Background(), "777454765", "Fintech-test-passphrase-2026", "Pending Customer")
	if err != nil {
		t.Fatal(err)
	}
	if registered.User.Status != "pending_verification" {
		t.Fatalf("expected pending verification account, got %q", registered.User.Status)
	}
	if _, err := authService.Authenticate(context.Background(), registered.Token); err == nil {
		t.Fatal("pending account must not authenticate against ordinary API routes")
	}
	if _, err := authService.AuthenticateForPhoneVerification(context.Background(), registered.Token); err != nil {
		t.Fatalf("pending account must be allowed to verify its phone: %v", err)
	}

	store := &fakeStore{}
	sender := &fakeSender{messageID: "pending-registration-otp"}
	phoneService := NewService(store, sender, []byte("0123456789abcdef0123456789abcdef"), nil)
	handler := NewHandler(authService, phoneService)
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/otp", strings.NewReader(`{"phone":"777454765"}`))
	request.Header.Set("Authorization", "Bearer "+registered.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("pending account should be able to request its verification code, got %d %s", response.Code, response.Body.String())
	}
	if sender.code == "" || store.challenge.Purpose != PurposePhoneVerification {
		t.Fatal("phone verification challenge was not issued")
	}
}

func TestPendingStaffCanUseOnlyPhoneEnrollmentEndpoints(t *testing.T) {
	authDB := &authStore{sessions: map[string]auth.Session{}}
	passwordHash, err := auth.HashPassword("staff-password-123")
	if err != nil {
		t.Fatal(err)
	}
	authDB.user = auth.User{ID: "pending-operations", Email: "pending-operations@example.test", PhoneE164: "+967777454765", Role: "operations", Status: "pending_verification", PasswordHash: passwordHash}
	authService := auth.NewService(authDB, nil)
	login, err := authService.LoginWithPhoneAndPassword(context.Background(), authDB.user.PhoneE164, "staff-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if !login.MFAEnrollmentRequired {
		t.Fatal("staff login must return restricted enrollment token")
	}
	phoneStore := &fakeStore{}
	sender := &fakeSender{messageID: "staff-enrollment-otp"}
	phoneService := NewService(phoneStore, sender, []byte("0123456789abcdef0123456789abcdef"), nil)
	handler := NewHandler(authService, phoneService)
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/phone/otp", strings.NewReader(`{"phone":"777454765"}`))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusAccepted || phoneStore.challenge.UserID != authDB.user.ID {
		t.Fatalf("pending staff should be able to enroll phone: %d %s", response.Code, response.Body.String())
	}
	if _, err := authService.Authenticate(context.Background(), login.Token); err == nil {
		t.Fatal("restricted staff enrollment token must not authorize operational APIs")
	}
}
