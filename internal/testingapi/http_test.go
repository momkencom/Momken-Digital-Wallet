package testingapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDemoEndpointRequiresTestingToken(t *testing.T) {
	h := NewHandler(true, "0123456789abcdef0123456789abcdef", "246810")
	req := httptest.NewRequest(http.MethodGet, "/v1/testing/demo", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized { t.Fatalf("expected 401, got %d", rec.Code) }
}

func TestDemoEndpointReturnsFixturesWithoutCaching(t *testing.T) {
	h := NewHandler(true, "0123456789abcdef0123456789abcdef", "246810")
	req := httptest.NewRequest(http.MethodGet, "/v1/testing/demo", nil)
	req.Header.Set("X-Testing-Token", "0123456789abcdef0123456789abcdef")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK { t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String()) }
	if rec.Header().Get("Cache-Control") != "no-store" { t.Fatal("demo response must not be cached") }
	var body struct { OTP struct { Code string `json:"code"` } `json:"otp"`; Fixtures map[string]any `json:"fixtures"` }
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil { t.Fatal(err) }
	if body.OTP.Code != "246810" || body.Fixtures["registration"] == nil { t.Fatalf("unexpected demo response: %s", rec.Body.String()) }
}

func TestDisabledDemoEndpointDoesNotRegisterRoute(t *testing.T) {
	h := NewHandler(false, "0123456789abcdef0123456789abcdef", "246810")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/testing/demo", nil))
	if rec.Code != http.StatusNotFound { t.Fatalf("expected 404, got %d", rec.Code) }
}

func TestDemoEndpointRejectsInvalidDemoCodeConfiguration(t *testing.T) {
	h := NewHandler(true, "0123456789abcdef0123456789abcdef", "not-an-otp")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/testing/demo", nil))
	if rec.Code != http.StatusNotFound { t.Fatalf("expected 404, got %d", rec.Code) }
}
