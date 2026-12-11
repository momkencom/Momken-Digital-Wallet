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
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/register", bytes.NewBufferString(`{"phone":"777454765","password":"a-long-password-123"}`))
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	var result Result
	if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.User.Role != "customer" || result.User.PhoneE164 != "+967777454765" || result.Token == "" {
		t.Fatalf("unexpected registration result: %+v", result)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("password_hash")) || bytes.Contains(rec.Body.Bytes(), []byte("argon2")) {
		t.Fatal("response must never disclose password hash")
	}
}
func TestRegisterEndpointRejectsClientSuppliedRole(t *testing.T) {
	handler := NewHandler(NewService(newMemoryStore(), nil))
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/register", bytes.NewBufferString(`{"phone":"777454765","password":"a-long-password-123","role":"admin"}`))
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
	result, err := service.RegisterWithName(t.Context(), "profile-http@example.com", "long-password-123", "Customer One")
	if err != nil {
		t.Fatal(err)
	}
	if result.User.DisplayName != "Customer One" {
		t.Fatalf("display name missing from account creation: %+v", result.User)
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
	service := NewService(newMemoryStore(), nil)
	created, err := service.Register(t.Context(), "strict-profile@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(service)
	unauthorized := httptest.NewRequest(http.MethodPatch, "/v1/auth/me", bytes.NewBufferString(`{"display_name":"Valid Customer"}`))
	unauthorizedResponse := httptest.NewRecorder()
	handler.ServeHTTP(unauthorizedResponse, unauthorized)
	if unauthorizedResponse.Code != http.StatusUnauthorized {
		t.Fatalf("expected unauthenticated profile update to return 401, got %d", unauthorizedResponse.Code)
	}
	for _, body := range []string{`{"display_name":"Valid Customer","role":"admin"}`, `{"display_name":"Valid Customer"} {"extra":true}`} {
		req := httptest.NewRequest(http.MethodPatch, "/v1/auth/me", bytes.NewBufferString(body))
		req.Header.Set("Authorization", "Bearer "+created.Token)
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

func TestPhoneRegisterAndPasswordLoginRequiresMFA(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)})
	service.SetPhoneLoginChallengeIssuer(&fakePhoneLoginIssuer{result: PhoneLoginChallenge{ChallengeID: "mfa-challenge", DeliveryStatus: "accepted", ExpiresAt: time.Date(2026, 12, 8, 12, 5, 0, 0, time.UTC)}})
	handler := NewHandler(service)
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
	user.Status = "active"
	store.usersByPhone[created.User.PhoneE164] = user
	store.usersByEmail[""] = user
	login := httptest.NewRequest(http.MethodPost, "/v1/auth/login", bytes.NewBufferString(`{"phone":"777454765","password":"a-long-password-123"}`))
	loggedIn := httptest.NewRecorder()
	handler.ServeHTTP(loggedIn, login)
	if loggedIn.Code != http.StatusAccepted {
		t.Fatalf("expected 202 MFA challenge, got %d: %s", loggedIn.Code, loggedIn.Body.String())
	}
	var result Result
	if err := json.Unmarshal(loggedIn.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.MFARequired || result.ChallengeID != "mfa-challenge" || result.Token != "" || result.RefreshToken != "" {
		t.Fatalf("phone password login must not issue session before OTP: %+v", result)
	}
	if strings.Contains(loggedIn.Body.String(), "access_token") || strings.Contains(loggedIn.Body.String(), "refresh_token") || strings.Contains(loggedIn.Body.String(), "password_hash") {
		t.Fatalf("MFA challenge response must not contain session credentials or password data: %s", loggedIn.Body.String())
	}
}

func TestLogoutAllEndpointRequiresBearerAndRevokesAllSessions(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)})
	service.SetPhoneLoginChallengeIssuer(&fakePhoneLoginIssuer{})
	first, err := service.Register(t.Context(), "logout-all-http@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	secondChallenge, err := loginRegisteredFixture(t, service, store, "logout-all-http@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.CompletePhoneLogin(t.Context(), secondChallenge.ChallengeID, store.usersByEmail["logout-all-http@example.com"].PhoneE164, "123456")
	if err != nil {
		t.Fatal(err)
	}
	handler := NewHandler(service)
	unauth := httptest.NewRecorder()
	handler.ServeHTTP(unauth, httptest.NewRequest(http.MethodPost, "/v1/auth/logout-all", nil))
	if unauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", unauth.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/logout-all", nil)
	req.Header.Set("Authorization", "Bearer "+first.Token)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", response.Code, response.Body.String())
	}
	for _, token := range []string{first.Token, second.Token} {
		if _, err := service.Authenticate(t.Context(), token); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("expected revoked session, got %v", err)
		}
	}
}

func TestPasswordRecoveryRequestDoesNotDiscloseAccountExistence(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Now().UTC()})
	created, err := service.Register(t.Context(), "recovery-http@example.com", "old-password-123")
	if err != nil {
		t.Fatal(err)
	}
	service.SetPasswordRecoveryChallengeIssuer(&fakePasswordRecoveryIssuer{})
	handler := NewHandler(service)
	existing := httptest.NewRecorder()
	handler.ServeHTTP(existing, httptest.NewRequest(http.MethodPost, "/v1/auth/password/recovery/request", strings.NewReader(`{"phone":"777454765"}`)))
	unknown := httptest.NewRecorder()
	handler.ServeHTTP(unknown, httptest.NewRequest(http.MethodPost, "/v1/auth/password/recovery/request", strings.NewReader(`{"phone":"777454766"}`)))
	if existing.Code != http.StatusAccepted || unknown.Code != http.StatusAccepted {
		t.Fatalf("recovery request must return the same accepted status: existing=%d unknown=%d", existing.Code, unknown.Code)
	}
	var a, b map[string]any
	if err := json.Unmarshal(existing.Body.Bytes(), &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(unknown.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	if a["message"] != b["message"] || a["challenge_id"] == b["challenge_id"] {
		t.Fatalf("response must be generic while returning opaque challenge IDs: existing=%v unknown=%v", a, b)
	}
	if created.Token == "" {
		t.Fatal("expected registered account session")
	}
}

func TestPasswordRecoveryCompletionEndpointValidatesAndResetsPassword(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Now().UTC()})
	created, err := service.Register(t.Context(), "recovery-complete@example.com", "old-password-123")
	if err != nil {
		t.Fatal(err)
	}
	service.SetPasswordRecoveryChallengeIssuer(&fakePasswordRecoveryIssuer{})
	handler := NewHandler(service)
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/password/recovery/complete", strings.NewReader(`{"phone":"777454765","challenge_id":"recovery-challenge","code":"123456","new_password":"new-password-456"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("expected password reset, got %d: %s", response.Code, response.Body.String())
	}
	if _, err := service.Authenticate(t.Context(), created.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("password recovery must revoke old session: %v", err)
	}
}

func TestPendingStaffEmailLoginIsRejected(t *testing.T) {
	store := newMemoryStore()
	user := User{ID: "pending-admin-http", Email: "pending-admin-http@example.com", Role: "admin", Status: "pending_verification", PasswordHash: mustHashPassword(t, "staff-password-123")}
	store.usersByEmail[user.Email] = user
	handler := NewHandler(NewService(store, testClock{time.Now().UTC()}))
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/login", strings.NewReader(`{"email":"pending-admin-http@example.com","password":"staff-password-123"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("email-only staff login must be rejected: %d %s", response.Code, response.Body.String())
	}
}

func TestRevokeOtherSessionsEndpointKeepsCurrentSession(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)})
	current, err := service.Register(t.Context(), "revoke-others-http@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	otherHash := hashToken("other-http-session-token")
	store.sessions[otherHash] = Session{TokenHash: otherHash, UserID: current.User.ID, ExpiresAt: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)}
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/sessions/revoke-others", nil)
	req.Header.Set("Authorization", "Bearer "+current.Token)
	res := httptest.NewRecorder()
	NewHandler(service).ServeHTTP(res, req)
	if res.Code != http.StatusOK || !strings.Contains(res.Body.String(), `"revoked_count":1`) {
		t.Fatalf("expected one revoked session, got %d: %s", res.Code, res.Body.String())
	}
	if store.revoked[hashToken(current.Token)] || !store.revoked[otherHash] {
		t.Fatal("endpoint did not preserve current session and revoke the other session")
	}
}

func TestPublicAuthEndpointsRejectEmailIdentifiers(t *testing.T) {
	handler := NewHandler(NewService(newMemoryStore(), nil))
	cases := []struct{ path, body string }{
		{"/v1/auth/register", `{"email":"legacy@example.com","password":"a-long-password-123","display_name":"Legacy User"}`},
		{"/v1/auth/login", `{"email":"legacy@example.com","password":"a-long-password-123"}`},
		{"/v1/auth/login", `{"phone":"777454765","email":"legacy@example.com","password":"a-long-password-123"}`},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewBufferString(tc.body))
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s must reject email-based auth with 400; got %d: %s", tc.path, rec.Code, rec.Body.String())
		}
	}
}

func TestLoginRejectsMalformedPhoneAsBadRequestWithoutChangingUnknownPhoneResponse(t *testing.T) {
	handler := NewHandler(NewService(newMemoryStore(), nil))
	for _, tc := range []struct {
		name  string
		phone string
		want  int
	}{
		{name: "malformed phone", phone: "123", want: http.StatusBadRequest},
		{name: "unknown valid Yemen mobile", phone: "777000001", want: http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := `{"phone":"` + tc.phone + `","password":"a-long-password-123"}`
			req := httptest.NewRequest(http.MethodPost, "/v1/auth/login", strings.NewReader(body))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, req)
			if response.Code != tc.want {
				t.Fatalf("expected %d, got %d: %s", tc.want, response.Code, response.Body.String())
			}
		})
	}
}

func TestPublicPhoneRegistrationAndLoginAcceptPhoneOnly(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)})
	handler := NewHandler(service)
	register := httptest.NewRequest(http.MethodPost, "/v1/auth/register", bytes.NewBufferString(`{"phone":"777454765","password":"a-long-password-123","display_name":"Phone Only"}`))
	registered := httptest.NewRecorder()
	handler.ServeHTTP(registered, register)
	if registered.Code != http.StatusCreated {
		t.Fatalf("phone registration failed: %d %s", registered.Code, registered.Body.String())
	}
	var result Result
	if err := json.Unmarshal(registered.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result.User.PhoneE164 != "+967777454765" || result.User.Email != "" {
		t.Fatalf("expected phone-only identity: %+v", result.User)
	}
}

func TestEveryProtectedAuthRouteRejectsMissingBearerToken(t *testing.T) {
	handler := NewHandler(NewService(newMemoryStore(), testClock{time.Now().UTC()}))
	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/v1/auth/me", ""},
		{http.MethodPatch, "/v1/auth/me", ""},
		{http.MethodPost, "/v1/auth/me/alternate-number", ""},
		{http.MethodGet, "/v1/auth/sessions", ""},
		{http.MethodDelete, "/v1/auth/sessions/" + strings.Repeat("a", 64), ""},
		{http.MethodPost, "/v1/auth/sessions/revoke-others", ""},
		{http.MethodPost, "/v1/auth/logout", ""},
		{http.MethodPost, "/v1/auth/logout-all", ""},
		{http.MethodPost, "/v1/auth/change-password", ""},
	}
	for _, tc := range cases {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, req)
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("protected endpoint accepted missing bearer token: got %d, body=%s", response.Code, response.Body.String())
			}
			if response.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("authentication response must not be cached: %q", response.Header().Get("Cache-Control"))
			}
		})
	}
}

func TestProtectedProfileAndPasswordRoutesRejectInvalidBearerBeforeParsingBody(t *testing.T) {
	handler := NewHandler(NewService(newMemoryStore(), testClock{time.Now().UTC()}))
	for _, tc := range []struct{ method, path string }{
		{http.MethodPost, "/v1/auth/change-password"},
		{http.MethodPatch, "/v1/auth/me"},
		{http.MethodPost, "/v1/auth/me/alternate-number"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(""))
			req.Header.Set("Authorization", "Bearer invalid-test-token")
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, req)
			if response.Code != http.StatusUnauthorized {
				t.Fatalf("invalid bearer token must be rejected before body validation, got %d: %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestIndividualRegistrationReturnsExplicitPhoneVerificationNextStep(t *testing.T) {
	handler := NewHandler(NewService(newMemoryStore(), testClock{time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)}))
	req := httptest.NewRequest(http.MethodPost, "/v1/individual/register", strings.NewReader(`{"phone":"٧٧٧٤٥٤٧٦٥","password":"a-long-password-123","password_confirmation":"a-long-password-123","first_name":"Daoud","last_name":"Al Barakani","gender":"male"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", response.Code, response.Body.String())
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	var nextStep string
	if err := json.Unmarshal(body["next_step"], &nextStep); err != nil || nextStep != "verify_phone" {
		t.Fatalf("expected next_step=verify_phone, got %q (%s)", nextStep, body["next_step"])
	}
	var walletAccessEnabled bool
	if err := json.Unmarshal(body["wallet_access_enabled"], &walletAccessEnabled); err != nil || walletAccessEnabled {
		t.Fatalf("wallet access must remain disabled before phone verification: %s", body["wallet_access_enabled"])
	}
	var verification map[string]string
	if err := json.Unmarshal(body["verification"], &verification); err != nil {
		t.Fatal(err)
	}
	if verification["request_otp"] != "POST /v1/auth/phone/otp" || verification["verify_otp"] != "POST /v1/auth/phone/verify" {
		t.Fatalf("unexpected verification instructions: %+v", verification)
	}
}

func TestIndividualRegistrationRejectsMismatchedPasswordConfirmation(t *testing.T) {
	handler := NewHandler(NewService(newMemoryStore(), nil))
	req := httptest.NewRequest(http.MethodPost, "/v1/individual/register", strings.NewReader(`{"phone":"777454765","password":"a-long-password-123","password_confirmation":"a-different-password"}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for mismatched password confirmation, got %d: %s", response.Code, response.Body.String())
	}
}

func TestIndividualProfileFieldsAreRequired(t *testing.T) {
	cases := []string{`{"phone":"777454765","password":"a-long-password-123","first_name":"A","last_name":"B","gender":"other"}`, `{"phone":"777454765","password":"a-long-password-123","last_name":"B","gender":"female"}`}
	for _, body := range cases {
		w := httptest.NewRecorder()
		NewHandler(NewService(newMemoryStore(), nil)).ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/v1/individual/register", strings.NewReader(body)))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", w.Code, w.Body.String())
		}
	}
}

func TestIndividualRegistrationStoresFourNamePartsAndGender(t *testing.T) {
	response := httptest.NewRecorder()
	body := `{"phone":"777454765","password":"a-long-password-123","first_name":"Daoud","second_name":"Yahya","third_name":"Ali","last_name":"Barakani","gender":"male"}`
	NewHandler(NewService(newMemoryStore(), nil)).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/individual/register", strings.NewReader(body)))
	if response.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", response.Code, response.Body.String())
	}
	var payload struct {
		User User `json:"user"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	u := payload.User
	if u.FirstName != "Daoud" || u.SecondName != "Yahya" || u.ThirdName != "Ali" || u.LastName != "Barakani" || u.Gender != "male" {
		t.Fatalf("profile fields not persisted in response: %+v", u)
	}
	if u.DisplayName != "Daoud Yahya Ali Barakani" {
		t.Fatalf("unexpected display name %q", u.DisplayName)
	}
}

func TestIndividualRegistrationRejectsMissingLastNameAndInvalidGender(t *testing.T) {
	for _, body := range []string{
		`{"phone":"777454765","password":"a-long-password-123","first_name":"Daoud","gender":"female"}`,
		`{"phone":"777454765","password":"a-long-password-123","first_name":"Daoud","last_name":"Barakani","gender":"other"}`,
	} {
		response := httptest.NewRecorder()
		NewHandler(NewService(newMemoryStore(), nil)).ServeHTTP(response, httptest.NewRequest(http.MethodPost,
			"/v1/individual/register", strings.NewReader(body)))
		if response.Code != http.StatusBadRequest {
			t.Fatalf("expected 400, got %d: %s", response.Code, response.Body.String())
		}
	}
}

func TestRefreshRejectsMalformedBodyWithJSONAPIError(t *testing.T) {
	handler := NewHandler(NewService(newMemoryStore(), testClock{time.Now().UTC()}))
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/refresh", bytes.NewBufferString(`{}`))
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d: %s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("expected JSON error content type, got %q", response.Header().Get("Content-Type"))
	}
	var body map[string]string
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body["error"] == "" {
		t.Fatalf("expected APIError JSON body, got %q (err=%v)", response.Body.String(), err)
	}
}

func TestRegistrationAndLoginRejectMalformedBodiesWithJSONAPIError(t *testing.T) {
	handler := NewHandler(NewService(newMemoryStore(), testClock{time.Now().UTC()}))
	for _, route := range []string{"/v1/auth/register", "/v1/individual/register", "/v1/auth/login"} {
		t.Run(route, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, route, bytes.NewBufferString(`{}`))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("expected 400, got %d: %s", response.Code, response.Body.String())
			}
			if !strings.Contains(response.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("expected JSON error content type, got %q", response.Header().Get("Content-Type"))
			}
			var body map[string]string
			if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body["error"] == "" {
				t.Fatalf("expected APIError JSON body, got %q (err=%v)", response.Body.String(), err)
			}
		})
	}
}
