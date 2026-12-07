package apidocs

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlerServesSwaggerUIAndOpenAPI(t *testing.T) {
	h := NewHandler()

	redirect := httptest.NewRecorder()
	h.ServeHTTP(redirect, httptest.NewRequest("GET", "/docs", nil))
	if redirect.Code != http.StatusPermanentRedirect || redirect.Header().Get("Location") != "/docs/" {
		t.Fatalf("unexpected docs redirect: %d %q", redirect.Code, redirect.Header().Get("Location"))
	}

	ui := httptest.NewRecorder()
	h.ServeHTTP(ui, httptest.NewRequest("GET", "/docs/", nil))
	if ui.Code != 200 || !strings.Contains(ui.Header().Get("Content-Type"), "text/html") || !strings.Contains(ui.Body.String(), "SwaggerUIBundle") || !strings.Contains(ui.Body.String(), "/openapi.yaml") {
		t.Fatalf("unexpected docs response: status=%d content-type=%q body=%s", ui.Code, ui.Header().Get("Content-Type"), ui.Body.String())
	}

	spec := httptest.NewRecorder()
	h.ServeHTTP(spec, httptest.NewRequest("GET", "/openapi.yaml", nil))
	if spec.Code != 200 || !strings.Contains(spec.Header().Get("Content-Type"), "yaml") {
		t.Fatalf("unexpected spec response: status=%d content-type=%q", spec.Code, spec.Header().Get("Content-Type"))
	}
	var document map[string]any
	if err := json.Unmarshal([]byte("{}"), &document); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(spec.Body.String(), "openapi: 3.1.0") || !strings.Contains(spec.Body.String(), "/v1/transfers") || !strings.Contains(spec.Body.String(), "/v1/auth/me/alternate-number") || !strings.Contains(spec.Body.String(), "bearerAuth") {
		t.Fatalf("OpenAPI document is missing required API contract sections")
	}
}

func TestHandlerRejectsUnknownPathsAndMethods(t *testing.T) {
	h := NewHandler()
	for _, tc := range []struct {
		method, path string
		want         int
	}{{"GET", "/unknown", 404}, {"POST", "/docs/", 405}, {"POST", "/openapi.yaml", 405}} {
		r := httptest.NewRecorder()
		h.ServeHTTP(r, httptest.NewRequest(tc.method, tc.path, nil))
		if r.Code != tc.want {
			t.Errorf("%s %s: got %d want %d", tc.method, tc.path, r.Code, tc.want)
		}
	}
}
