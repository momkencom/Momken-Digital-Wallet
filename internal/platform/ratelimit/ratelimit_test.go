package ratelimit

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeCounter struct {
	count int64
	err   error
	keys  []string
}

func (f *fakeCounter) Increment(_ context.Context, key string, _ time.Duration) (int64, error) {
	f.keys = append(f.keys, key)
	return f.count, f.err
}

func TestMiddlewareLimitsConfiguredRouteAndReturnsRetryAfter(t *testing.T) {
	counter := &fakeCounter{count: 3}
	middleware := New(counter, []Rule{{Name: "login", Method: http.MethodPost, Path: "/v1/auth/login", Limit: 2, Window: time.Minute}})
	called := false
	handler := middleware.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(http.StatusOK) }))
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/login", nil)
	req.RemoteAddr = "198.51.100.10:1234"
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusTooManyRequests || called {
		t.Fatalf("expected blocked request, got %d", response.Code)
	}
	if response.Header().Get("Retry-After") != "60" {
		t.Fatalf("expected Retry-After 60, got %q", response.Header().Get("Retry-After"))
	}
	if !strings.Contains(response.Body.String(), "rate limit") {
		t.Fatalf("unexpected response: %s", response.Body.String())
	}
}

func TestMiddlewareUsesTrustedForwardedIPOnlyFromLoopbackProxy(t *testing.T) {
	counter := &fakeCounter{count: 1}
	middleware := New(counter, []Rule{{Name: "login", Method: http.MethodPost, Path: "/v1/auth/login", Limit: 10, Window: time.Minute}})
	handler := middleware.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for _, tc := range []struct{ remote, forwarded, want string }{
		{remote: "127.0.0.1:4000", forwarded: "203.0.113.8", want: "203.0.113.8"},
		{remote: "198.51.100.9:4000", forwarded: "203.0.113.8", want: "198.51.100.9"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/v1/auth/login", nil)
		req.RemoteAddr = tc.remote
		req.Header.Set("X-Real-IP", tc.forwarded)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusNoContent {
			t.Fatalf("unexpected response %d", response.Code)
		}
		key := counter.keys[len(counter.keys)-1]
		if !strings.Contains(key, hashIP(tc.want)) {
			t.Fatalf("rate-limit key does not use trusted address %s: %s", tc.want, key)
		}
	}
}

func TestMiddlewareFailsClosedWhenCounterUnavailable(t *testing.T) {
	counter := &fakeCounter{err: errors.New("redis down")}
	middleware := New(counter, []Rule{{Name: "refresh", Method: http.MethodPost, Path: "/v1/auth/refresh", Limit: 20, Window: time.Minute}})
	handler := middleware.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Fatal("handler must not run") }))
	req := httptest.NewRequest(http.MethodPost, "/v1/auth/refresh", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503, got %d", response.Code)
	}
}

func TestMiddlewareDoesNotCountUnconfiguredRoutes(t *testing.T) {
	counter := &fakeCounter{count: 1}
	middleware := New(counter, []Rule{{Name: "login", Method: http.MethodPost, Path: "/v1/auth/login", Limit: 10, Window: time.Minute}})
	handler := middleware.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	req := httptest.NewRequest(http.MethodGet, "/v1/wallets", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	if response.Code != http.StatusOK || len(counter.keys) != 0 {
		t.Fatalf("unconfigured route should bypass counter: status=%d keys=%v", response.Code, counter.keys)
	}
}

type keyedCounter struct {
	counts map[string]int64
	keys   []string
}

func (c *keyedCounter) Increment(_ context.Context, key string, _ time.Duration) (int64, error) {
	if c.counts == nil {
		c.counts = map[string]int64{}
	}
	c.counts[key]++
	c.keys = append(c.keys, key)
	return c.counts[key], nil
}

func TestLoginAccountLimitAppliesAcrossIPsAndRestoresRequestBody(t *testing.T) {
	counter := &keyedCounter{}
	rules := []Rule{
		{Name: "login-ip", Method: http.MethodPost, Path: "/v1/auth/login", Limit: 100, Window: time.Minute},
		{Name: "login-account", Method: http.MethodPost, Path: "/v1/auth/login", Limit: 2, Window: time.Hour, Identity: "login"},
	}
	middleware := NewWithIdentitySecret(counter, rules, []byte("0123456789abcdef0123456789abcdef"))
	calls := 0
	handler := middleware.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		if string(body) != `{"phone":"777454765","password":"not-read-by-middleware"}` {
			t.Fatalf("middleware consumed or changed login body: %s", body)
		}
		calls++
		w.WriteHeader(http.StatusNoContent)
	}))
	for i := 1; i <= 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/v1/auth/login", strings.NewReader(`{"phone":"777454765","password":"not-read-by-middleware"}`))
		req.RemoteAddr = fmt.Sprintf("198.51.100.%d:1234", i)
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if i < 3 && response.Code != http.StatusNoContent {
			t.Fatalf("request %d should pass: %d %s", i, response.Code, response.Body.String())
		}
		if i == 3 && response.Code != http.StatusTooManyRequests {
			t.Fatalf("third account attempt should be limited across IPs: %d %s", response.Code, response.Body.String())
		}
	}
	if calls != 2 {
		t.Fatalf("expected two allowed requests, got %d", calls)
	}
	if len(counter.keys) != 6 {
		t.Fatalf("expected IP and account counters for each attempt, got %d keys", len(counter.keys))
	}
	accountKey := counter.keys[1]
	if strings.Contains(accountKey, "777454765") || !strings.HasPrefix(accountKey, "momken:api:rate-limit:login-account:") {
		t.Fatalf("account limiter must use a hashed identifier key: %s", accountKey)
	}
	if counter.keys[3] != accountKey || counter.keys[5] != accountKey {
		t.Fatalf("same phone across IPs must share one account bucket: %v", counter.keys)
	}
}

func TestLoginAccountIdentityUsesServerPepper(t *testing.T) {
	secretA := []byte("0123456789abcdef0123456789abcdef")
	secretB := []byte("abcdef0123456789abcdef0123456789")
	first := NewWithIdentitySecret(&fakeCounter{}, nil, secretA)
	second := NewWithIdentitySecret(&fakeCounter{}, nil, secretB)
	identity := "phone:+967777454765"
	if first.hashIdentity(identity) == second.hashIdentity(identity) {
		t.Fatal("account rate-limit identifiers must be keyed with the server pepper")
	}
	if first.hashIdentity(identity) != first.hashIdentity(identity) {
		t.Fatal("same identity and pepper must produce a stable bucket")
	}
}
