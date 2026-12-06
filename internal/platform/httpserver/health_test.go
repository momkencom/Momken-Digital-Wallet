package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakeDependency struct{ err error }

func (f fakeDependency) Ping(context.Context) error { return f.err }

func TestLiveHealthReturnsOK(t *testing.T) {
	handler := newHealthHandler(fakeDependency{}, fakeDependency{})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/health/live", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("expected status %d, got %d", http.StatusOK, recorder.Code)
	}
}
func TestReadyHealthRequiresAllDependencies(t *testing.T) {
	handler := newHealthHandler(fakeDependency{}, fakeDependency{err: context.DeadlineExceeded})
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/health/ready", nil))
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status %d, got %d", http.StatusServiceUnavailable, recorder.Code)
	}
	var body struct {
		Status string            `json:"status"`
		Checks map[string]string `json:"checks"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if body.Status != "not_ready" || body.Checks["redis"] != "unavailable" {
		t.Fatalf("unexpected readiness response: %+v", body)
	}
}
