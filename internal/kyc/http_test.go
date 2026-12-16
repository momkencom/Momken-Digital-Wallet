package kyc

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type httpAuthStore struct{ user auth.User }

func (s httpAuthStore) CreateUserWithSession(context.Context, auth.User, auth.Session) (auth.User, error) {
	return auth.User{}, nil
}
func (s httpAuthStore) UserByID(context.Context, string) (auth.User, error) { return s.user, nil }
func (s httpAuthStore) CreateSessionWithAudit(context.Context, auth.Session, string, string) error {
	return nil
}
func (s httpAuthStore) SessionByTokenHash(context.Context, string) (auth.Session, error) {
	return auth.Session{UserID: s.user.ID, ExpiresAt: time.Now().Add(time.Hour)}, nil
}
func (s httpAuthStore) RevokeSessionWithAudit(context.Context, string, string) error { return nil }

type httpPermissionChecker struct{ allowed bool }

func (c httpPermissionChecker) HasAdminPermission(context.Context, string, string) (bool, error) {
	return c.allowed, nil
}

func TestKYCSubmissionAPIRequiresSecretsAndNeverCaches(t *testing.T) {
	verified := time.Now().UTC()
	a := auth.NewService(httpAuthStore{user: auth.User{ID: "customer-1", Role: "customer", Status: "active", PhoneVerifiedAt: &verified}}, nil)
	h := NewHandler(a, NewService(&fakeStore{}, "", ""), httpPermissionChecker{})
	body := `{"legal_name":"Test Person","date_of_birth":"1990-01-01","document_type":"passport","issuing_country":"YE","document_number":"12345678","document_expiry_date":"2030-01-01T00:00:00Z","consent_version":"kyc-cdd-v1","consented":true}`
	r := httptest.NewRequest(http.MethodPost, "/v1/kyc/cases", strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer valid-test-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("missing secrets must fail closed, got %d: %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("sensitive KYC response must not be cached: %v", w.Header())
	}
}

func TestKYCAdminEndpointsRequireDedicatedPermission(t *testing.T) {
	a := auth.NewService(httpAuthStore{user: auth.User{ID: "admin-1", Role: "admin", Status: "active"}}, nil)
	h := NewHandler(a, NewService(&fakeStore{}, strings.Repeat("e", 32), strings.Repeat("h", 32)), httpPermissionChecker{allowed: false})
	r := httptest.NewRequest(http.MethodGet, "/v1/admin/kyc/cases", nil)
	r.Header.Set("Authorization", "Bearer valid-test-token")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("KYC admin route must enforce explicit permission, got %d", w.Code)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("KYC admin response must not be cached")
	}
}

func TestKYCSubmissionAndCurrentCaseReturnTypedOwnerScopedResponses(t *testing.T) {
	for _, role := range []string{"customer", "merchant"} {
		t.Run(role, func(t *testing.T) {
			verified := time.Now().UTC()
			user := auth.User{ID: "kyc-" + role, Role: role, Status: "active", PhoneVerifiedAt: &verified}
			a := auth.NewService(httpAuthStore{user: user}, nil)
			store := &fakeStore{}
			service := NewService(store, strings.Repeat("e", 32), strings.Repeat("h", 32))
			h := NewHandler(a, service, httpPermissionChecker{allowed: true})
			body := `{"legal_name":"Test Person","date_of_birth":"1990-01-01","document_type":"passport","issuing_country":"YE","document_number":"AB12345678","document_expiry_date":"2030-01-01T00:00:00Z","consent_version":"kyc-cdd-v1","consented":true}`
			request := httptest.NewRequest(http.MethodPost, "/v1/kyc/cases", strings.NewReader(body))
			request.Header.Set("Authorization", "Bearer valid-test-token")
			response := httptest.NewRecorder()
			h.ServeHTTP(response, request)
			if response.Code != http.StatusCreated || !strings.Contains(response.Body.String(), `"status":"submitted"`) {
				t.Fatalf("%s should submit KYC: %d %s", role, response.Code, response.Body.String())
			}
			if strings.Contains(response.Body.String(), "AB12345678") || strings.Contains(response.Body.String(), "Test Person") {
				t.Fatalf("KYC response exposed raw identity data: %s", response.Body.String())
			}
			store.own = store.submitted
			current := httptest.NewRequest(http.MethodGet, "/v1/kyc/cases/current", nil)
			current.Header.Set("Authorization", "Bearer valid-test-token")
			currentResponse := httptest.NewRecorder()
			h.ServeHTTP(currentResponse, current)
			if currentResponse.Code != http.StatusOK || !strings.Contains(currentResponse.Body.String(), store.submitted.ID) {
				t.Fatalf("%s should read own KYC case: %d %s", role, currentResponse.Code, currentResponse.Body.String())
			}
		})
	}
}

func TestKYCSubmissionRejectsPartnerAndUnverifiedCustomerRoles(t *testing.T) {
	for _, user := range []auth.User{
		{ID: "partner-1", Role: "partner", Status: "active"},
		{ID: "customer-unverified", Role: "customer", Status: "active"},
	} {
		if user.Role == "customer" {
			user.PhoneVerifiedAt = nil
		} else {
			verified := time.Now().UTC()
			user.PhoneVerifiedAt = &verified
		}
		a := auth.NewService(httpAuthStore{user: user}, nil)
		h := NewHandler(a, NewService(&fakeStore{}, strings.Repeat("e", 32), strings.Repeat("h", 32)), httpPermissionChecker{})
		request := httptest.NewRequest(http.MethodPost, "/v1/kyc/cases", strings.NewReader(`{}`))
		request.Header.Set("Authorization", "Bearer valid-test-token")
		response := httptest.NewRecorder()
		h.ServeHTTP(response, request)
		if response.Code != http.StatusForbidden {
			t.Errorf("role=%s verified=%t: expected 403, got %d %s", user.Role, user.PhoneVerifiedAt != nil, response.Code, response.Body.String())
		}
	}
}

func TestKYCOnboardingEndpointAcceptsOnlyContinuationAndDoesNotCreateSession(t *testing.T) {
	store:=&onboardingFakeStore{fakeStore:&fakeStore{},resolvedUserID:"pending-customer-1"}
	service:=NewService(store,strings.Repeat("e",32),strings.Repeat("h",32))
	h:=NewHandler(nil,service,httpPermissionChecker{})
	body:=`{"onboarding_token":"test-only-onboarding-continuation-token-value-123456789","legal_name":"Test Person","date_of_birth":"1990-01-01","document_type":"national_id","issuing_country":"YE","document_number":"12345678","document_expiry_date":null,"consent_version":"kyc-cdd-v1","consented":true}`
	request:=httptest.NewRequest(http.MethodPost,"/v1/kyc/onboarding/cases",strings.NewReader(body))
	response:=httptest.NewRecorder()
	h.ServeHTTP(response,request)
	if response.Code!=http.StatusCreated {t.Fatalf("valid continuation should submit KYC: %d %s",response.Code,response.Body.String())}
	if store.onboardingCase.UserID!="pending-customer-1" || store.onboardingHash=="" {
		t.Fatalf("case must bind to continuation-resolved pending account: %+v",store)
	}
	if response.Header().Get("Set-Cookie")!="" || strings.Contains(response.Body.String(),"Test Person") || strings.Contains(response.Body.String(),"12345678") {
		t.Fatalf("onboarding response must not create session or expose raw identity data: headers=%v body=%s",response.Header(),response.Body.String())
	}
}
