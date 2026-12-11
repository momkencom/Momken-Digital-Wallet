package partners

import (
	"context"
	"encoding/json"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type testAuthStore struct {
	user    auth.User
	session auth.Session
}

func (s *testAuthStore) CreateUserWithSession(_ context.Context, u auth.User, se auth.Session) (auth.User, error) {
	v := time.Now()
	u.PhoneVerifiedAt = &v
	u.Status = "active"
	s.user = u
	s.session = se
	return u, nil
}
func (s *testAuthStore) UserByID(context.Context, string) (auth.User, error) { return s.user, nil }
func (s *testAuthStore) CreateSessionWithAudit(context.Context, auth.Session, string, string) error {
	return nil
}
func (s *testAuthStore) SessionByTokenHash(context.Context, string) (auth.Session, error) {
	return s.session, nil
}
func (s *testAuthStore) RevokeSessionWithAudit(context.Context, string, string) error { return nil }

type testPartnerStore struct{ app Application }

func (s *testPartnerStore) Create(_ context.Context, user, org, kind, contact string) (Application, error) {
	s.app = Application{ID: "p1", UserID: user, OrganizationName: org, PartnerType: kind, ContactName: contact, Status: "pending"}
	return s.app, nil
}
func (s *testPartnerStore) Get(context.Context, string) (Application, error) {
	return s.app, nil
}
func TestPartnerRegisterCreatesPendingApplication(t *testing.T) {
	as := &testAuthStore{}
	svc := auth.NewService(as, nil)
	login, err := svc.Register(context.Background(), "partner@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store := &testPartnerStore{}
	h := NewHandler(svc, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/partner/register", strings.NewReader(`{"organization_name":"Regional Network","partner_type":"distribution","contact_name":"Partner Contact"}`))
	req.Header.Set("Authorization", "Bearer "+login.Token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != 201 || store.app.Status != "pending" || store.app.UserID != login.User.ID {
		t.Fatalf("unexpected response %d %s %+v", res.Code, res.Body.String(), store.app)
	}
}

func TestPartnerAuthenticationErrorsUseJSONContentType(t *testing.T) {
	handler := NewHandler(auth.NewService(&testAuthStore{}, nil), &testPartnerStore{})
	for _, route := range []struct{ method, path string }{
		{http.MethodPost, "/v1/partner/register"},
		{http.MethodGet, "/v1/partner/application"},
	} {
		request := httptest.NewRequest(route.method, route.path, nil)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("%s %s: expected 401, got %d", route.method, route.path, response.Code)
		}
		if !strings.Contains(response.Header().Get("Content-Type"), "application/json") {
			t.Errorf("%s %s: expected JSON content type, got %q", route.method, route.path, response.Header().Get("Content-Type"))
		}
		var body map[string]string
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body["error"] == "" {
			t.Errorf("%s %s: invalid APIError body %q", route.method, route.path, response.Body.String())
		}
	}
}

func TestPartnerApplicationReadReturnsOnlyAuthenticatedOwnersApplication(t *testing.T) {
	as := &testAuthStore{}
	svc := auth.NewService(as, nil)
	login, err := svc.Register(context.Background(), "partner-read@example.test", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store := &testPartnerStore{app: Application{ID: "partner-app-1", UserID: login.User.ID, OrganizationName: "Regional Network", PartnerType: "distribution", ContactName: "Partner Contact", Status: "pending"}}
	h := NewHandler(svc, store)
	request := httptest.NewRequest(http.MethodGet, "/v1/partner/application", nil)
	request.Header.Set("Authorization", "Bearer "+login.Token)
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"id":"partner-app-1"`) {
		t.Fatalf("owner should read own partner application: %d %s", response.Code, response.Body.String())
	}
	store.app.UserID = "another-customer"
	response = httptest.NewRecorder()
	h.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("partner application belonging to another user must not be returned: %d %s", response.Code, response.Body.String())
	}
}
