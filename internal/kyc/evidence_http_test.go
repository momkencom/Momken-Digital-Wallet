package kyc

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

func TestEvidenceUploadRouteRequiresCustomerAuthentication(t *testing.T) {
	verified := time.Now().UTC()
	a := auth.NewService(httpAuthStore{user: auth.User{
		ID: "customer-1", Role: "customer", Status: "active", PhoneVerifiedAt: &verified,
	}}, nil)
	h := NewHandler(a, NewService(&fakeStore{}, strings.Repeat("e", 32), strings.Repeat("h", 32)), httpPermissionChecker{})

	r := httptest.NewRequest(http.MethodPost, "/v1/kyc/cases/case-1/evidence/uploads", strings.NewReader("{}"))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("evidence upload must authenticate before inspecting upload data, got %d: %s", w.Code, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("evidence upload errors must not be cached")
	}
}
