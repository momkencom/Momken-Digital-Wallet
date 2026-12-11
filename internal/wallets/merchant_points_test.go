package wallets

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type merchantStoreFake struct {
	grants                                              map[string]bool
	application                                         MerchantApplication
	points                                              []MerchantPoint
	createdFor, pointName, status, reviewedBy, decision string
}

func (s *merchantStoreFake) HasAdminPermission(_ context.Context, role, permission string) (bool, error) {
	return s.grants[role+":"+permission], nil
}
func (s *merchantStoreFake) ApplyMerchant(_ context.Context, userID, name string) (MerchantApplication, error) {
	s.application = MerchantApplication{ID: "app_1", UserID: userID, BusinessName: name, Status: "pending"}
	return s.application, nil
}
func (s *merchantStoreFake) GetMerchantApplication(context.Context, string) (MerchantApplication, error) {
	return s.application, nil
}
func (s *merchantStoreFake) ListMerchantApplications(context.Context, int) ([]MerchantApplication, error) {
	return []MerchantApplication{s.application}, nil
}
func (s *merchantStoreFake) ReviewMerchantApplication(_ context.Context, actor, id, decision, reason string) (bool, error) {
	s.reviewedBy = actor
	s.decision = decision
	return true, nil
}
func (s *merchantStoreFake) ListMerchantPoints(_ context.Context, owner string) ([]MerchantPoint, error) {
	s.createdFor = owner
	return s.points, nil
}
func (s *merchantStoreFake) CreateMerchantPoint(_ context.Context, owner, name, description string) (MerchantPoint, error) {
	s.createdFor = owner
	s.pointName = name
	return MerchantPoint{ID: "pt_1", Number: "123456", Name: name, Status: "active"}, nil
}
func (s *merchantStoreFake) SetMerchantPointStatus(_ context.Context, owner, id, status string) (bool, error) {
	s.createdFor = owner
	s.status = status
	return true, nil
}
func TestMerchantApplicationRequiresCustomerAndCreatesPendingRequest(t *testing.T) {
	service, token := adminWalletAuth(t, "customer")
	store := &merchantStoreFake{}
	h := NewMerchantHandler(service, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/merchant/application", strings.NewReader("{\"business_name\":\"Market One\"}"))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusCreated || store.application.Status != "pending" || store.application.UserID == "" {
		t.Fatalf("application not created safely: %d %s", res.Code, res.Body.String())
	}
}
func TestMerchantApplicationRejectsMerchantDuplicateAndInvalidName(t *testing.T) {
	for _, tc := range []struct{ role, body string }{{"merchant", "{\"business_name\":\"Shop\"}"}, {"customer", "{\"business_name\":\" \"}"}} {
		service, token := adminWalletAuth(t, tc.role)
		store := &merchantStoreFake{}
		h := NewMerchantHandler(service, store)
		req := httptest.NewRequest(http.MethodPost, "/v1/merchant/application", strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer "+token)
		res := httptest.NewRecorder()
		h.ServeHTTP(res, req)
		if res.Code != http.StatusBadRequest {
			t.Fatalf("role=%s expected 400 got %d %s", tc.role, res.Code, res.Body.String())
		}
	}
}
func TestMerchantPointsAreUnavailableToNonMerchantAccounts(t *testing.T) {
	service, token := adminWalletAuth(t, "customer")
	h := NewMerchantHandler(service, &merchantStoreFake{})
	req := httptest.NewRequest(http.MethodGet, "/v1/merchant/points", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d %s", res.Code, res.Body.String())
	}
}
func TestMerchantCanCreatePointAndOwnerIsTakenFromSession(t *testing.T) {
	service, token := adminWalletAuth(t, "merchant")
	store := &merchantStoreFake{}
	h := NewMerchantHandler(service, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/merchant/points", strings.NewReader("{\"name\":\"Main Counter\",\"description\":\"Front desk\"}"))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusCreated || store.createdFor == "" || store.pointName != "Main Counter" {
		t.Fatalf("point create failed or owner not server-derived: %d %s", res.Code, res.Body.String())
	}
}
func TestMerchantPointRejectsForgedOwnerAndInvalidStatus(t *testing.T) {
	service, token := adminWalletAuth(t, "merchant")
	h := NewMerchantHandler(service, &merchantStoreFake{})
	req := httptest.NewRequest(http.MethodPost, "/v1/merchant/points", strings.NewReader("{\"name\":\"Counter\",\"owner_user_id\":\"other\"}"))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("forged owner accepted: %d %s", res.Code, res.Body.String())
	}
	req = httptest.NewRequest(http.MethodPatch, "/v1/merchant/points/pt_1/status", strings.NewReader("{\"status\":\"deleted\"}"))
	req.Header.Set("Authorization", "Bearer "+token)
	res = httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusBadRequest {
		t.Fatalf("invalid status accepted: %d %s", res.Code, res.Body.String())
	}
}
func TestAdminMerchantReviewRequiresExplicitPermission(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &merchantStoreFake{}
	h := NewMerchantHandler(service, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/merchant-applications/app_1/review", strings.NewReader("{\"decision\":\"approved\",\"reason\":\"business_verified\"}"))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusForbidden || store.reviewedBy != "" {
		t.Fatalf("review bypassed RBAC: %d %s", res.Code, res.Body.String())
	}
}

func TestMerchantPointNumberIsNumericAndSixToTwelveDigits(t *testing.T) {
	for i := 0; i < 500; i++ {
		number, err := randomPointNumber()
		if err != nil {
			t.Fatal(err)
		}
		if len(number) < 6 || len(number) > 12 {
			t.Fatalf("invalid point number length %q", number)
		}
		for _, c := range number {
			if c < 48 || c > 57 {
				t.Fatalf("non-numeric point number %q", number)
			}
		}
	}
}

func TestMerchantApplicationReviewUsesAuthenticatedAdminAndPermission(t *testing.T) {
	service, token := adminWalletAuth(t, "admin")
	store := &merchantStoreFake{grants: map[string]bool{"admin:admin.merchants.manage": true}}
	h := NewMerchantHandler(service, store)
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/merchant-applications/app_1/review", strings.NewReader("{\"decision\":\"approved\",\"reason\":\"business_verified\"}"))
	req.Header.Set("Authorization", "Bearer "+token)
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != http.StatusOK || store.reviewedBy == "" || store.decision != "approved" {
		t.Fatalf("admin review did not use authenticated actor: %d %s", res.Code, res.Body.String())
	}
}

func TestMerchantApplicationLimitParser(t *testing.T) {
	for raw, want := range map[string]int{"1": 1, "50": 50, "100": 100} {
		got, err := strconvAtoi(raw)
		if err != nil || got != want {
			t.Fatalf("strconvAtoi(%q)=(%d,%v), want %d", raw, got, err, want)
		}
	}
	for _, raw := range []string{"", "100001", "-1", "abc"} {
		if _, err := strconvAtoi(raw); err == nil {
			t.Fatalf("accepted invalid limit %q", raw)
		}
	}
}

func TestMerchantApplicationReadAndPointListReturnOwnerScopedSuccessResponses(t *testing.T) {
	service, token := adminWalletAuth(t, "merchant")
	user, err := service.Authenticate(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	store := &merchantStoreFake{
		application: MerchantApplication{ID: "merchant-app-1", UserID: user.ID, BusinessName: "Market One", Status: "approved"},
		points:      []MerchantPoint{{ID: "point-1", Number: "123456", Name: "Main Counter", Status: "active"}},
	}
	h := NewMerchantHandler(service, store)
	for _, tc := range []struct{ path, key, expected string }{
		{path: "/v1/merchant/application", key: "application", expected: `"business_name":"Market One"`},
		{path: "/v1/merchant/points", key: "points", expected: `"point_number":"123456"`},
	} {
		request := httptest.NewRequest(http.MethodGet, tc.path, nil)
		request.Header.Set("Authorization", "Bearer "+token)
		response := httptest.NewRecorder()
		h.ServeHTTP(response, request)
		if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), tc.expected) {
			t.Errorf("%s should return owner-scoped %s response: %d %s", tc.path, tc.key, response.Code, response.Body.String())
		}
	}
	store.application.UserID = "another-merchant"
	request := httptest.NewRequest(http.MethodGet, "/v1/merchant/application", nil)
	request.Header.Set("Authorization", "Bearer "+token)
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)
	if response.Code != http.StatusNotFound {
		t.Fatalf("application belonging to another user must not be returned: %d %s", response.Code, response.Body.String())
	}
}
