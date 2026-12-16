package testingapi

import (
 "encoding/json"
 "net/http"
 "net/http/httptest"
 "testing"
)

func TestDemoEndpointRequiresToken(t *testing.T) {
 h := NewHandler(true, "0123456789abcdef0123456789abcdef")
 rec := httptest.NewRecorder()
 h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/testing/demo", nil))
 if rec.Code != http.StatusUnauthorized { t.Fatalf("expected 401, got %d", rec.Code) }
}

func TestDemoEndpointReturnsFixturesWithoutCaching(t *testing.T) {
 h := NewHandler(true, "0123456789abcdef0123456789abcdef")
 req := httptest.NewRequest(http.MethodGet, "/v1/testing/demo", nil)
 req.Header.Set("X-Testing-Token", "0123456789abcdef0123456789abcdef")
 rec := httptest.NewRecorder()
 h.ServeHTTP(rec, req)
 if rec.Code != http.StatusOK { t.Fatalf("expected 200, got %d", rec.Code) }
 if rec.Header().Get("Cache-Control") != "no-store" { t.Fatal("response must not be cached") }
 var body map[string]any
 if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil { t.Fatal(err) }
 if body["environment"] != "development" || body["fixtures"] == nil { t.Fatalf("unexpected response: %s", rec.Body.String()) }
}

func TestDisabledEndpointIsNotRegistered(t *testing.T) {
 h := NewHandler(false, "0123456789abcdef0123456789abcdef")
 rec := httptest.NewRecorder()
 h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/testing/demo", nil))
 if rec.Code != http.StatusNotFound { t.Fatalf("expected 404, got %d", rec.Code) }
}
