package phoneverification

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestWAClientUsesTenantMessagesAPIAndDevicePairingChannel(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer momken_live_test" {
			t.Fatalf("missing business bearer key: %q", r.Header.Get("Authorization"))
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["to"] != "967712345678" || body["channel"] != "device_pairing" || !strings.Contains(body["message"], "654321") {
			t.Fatalf("unexpected WA payload: %#v", body)
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":"msg-1","status":"accepted","jid":"967712345678@s.whatsapp.net"}`))
	}))
	defer server.Close()
	client, err := NewWAClient(server.URL, "momken_live_test")
	if err != nil {
		t.Fatal(err)
	}
	client.httpClient = server.Client()
	id, err := client.SendOTP(context.Background(), "967712345678", "654321")
	if err != nil {
		t.Fatal(err)
	}
	if id != "msg-1" {
		t.Fatalf("unexpected message ID %q", id)
	}
}

func TestWAClientDoesNotFollowOTPRedirects(t *testing.T) {
	var redirected bool
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/messages":
			http.Redirect(w, r, "/capture", http.StatusTemporaryRedirect)
		case "/capture":
			redirected = true
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"unexpected","status":"accepted"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	client, err := NewWAClient(server.URL, "redirect-test-key")
	if err != nil {
		t.Fatal(err)
	}
	testClient := server.Client()
	testClient.CheckRedirect = client.httpClient.CheckRedirect
	client.httpClient = testClient
	_, err = client.SendOTP(context.Background(), "967712345678", "654321")
	if err == nil {
		t.Fatal("OTP provider redirect must not be followed")
	}
	if redirected {
		t.Fatal("OTP request was replayed to redirect destination")
	}
}

func TestWAClientMarksAcceptedResponseWithoutMessageIDAsUnknown(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"status":"accepted"}`))
	}))
	defer server.Close()
	client, err := NewWAClient(server.URL, "momken_live_test")
	if err != nil {
		t.Fatal(err)
	}
	client.httpClient = server.Client()
	_, err = client.SendOTP(context.Background(), "967712345678", "654321")
	if err != ErrProviderOutcomeUnknown {
		t.Fatalf("missing accepted message ID must be uncertain, got %v", err)
	}
}

func TestWAClientRequiresHTTPSForConfiguredBaseURL(t *testing.T) {
	if _, err := NewWAClient("http://wa.momken.com", "momken_live_test"); err != ErrProviderConfig {
		t.Fatalf("expected HTTPS requirement, got %v", err)
	}
}

func TestWAClientMarksGatewayFailureUnavailable(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	parsed.Scheme = "https"
	client := &WAClient{baseURL: parsed, apiKey: "key", httpClient: server.Client()}
	_, err = client.SendOTP(context.Background(), "967712345678", "654321")
	if !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("expected unavailable provider, got %v", err)
	}
}

func TestWAClientSendsIdempotentSecurityAlert(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer security-test-key" || r.Header.Get("Idempotency-Key") != "session-hash-123" {
			t.Fatalf("missing auth/idempotency headers: %#v", r.Header)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["to"] != "967712345678" || body["channel"] != "security_alert" || !strings.Contains(body["message"], "جهاز جديد") {
			t.Fatalf("unexpected security alert payload: %#v", body)
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":"security-msg-1","status":"accepted"}`))
	}))
	defer server.Close()
	client, err := NewWAClient(server.URL, "security-test-key")
	if err != nil {
		t.Fatal(err)
	}
	client.httpClient = server.Client()
	id, err := client.SendSecurityAlert(context.Background(), "967712345678", "تم تسجيل الدخول من جهاز جديد", "session-hash-123")
	if err != nil || id != "security-msg-1" {
		t.Fatalf("expected accepted security alert, id=%q err=%v", id, err)
	}
}

func TestWAClientExposesSafeProviderRejectionCode(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":"insufficient_scope","message":"sensitive provider detail"}`))
	}))
	defer server.Close()
	client, err := NewWAClient(server.URL, "test-key")
	if err != nil {
		t.Fatal(err)
	}
	client.httpClient = server.Client()
	_, err = client.SendOTP(context.Background(), "967712345678", "654321")
	var providerErr *ProviderHTTPError
	if !errors.As(err, &providerErr) {
		t.Fatalf("expected typed provider HTTP error, got %T: %v", err, err)
	}
	if providerErr.StatusCode != http.StatusForbidden || providerErr.Code != "insufficient_scope" {
		t.Fatalf("unexpected safe provider error: %+v", providerErr)
	}
	if strings.Contains(err.Error(), "sensitive provider detail") {
		t.Fatal("provider error must not expose arbitrary response text")
	}
}

func TestWAClientTrimsConfiguredAPIKey(t *testing.T) {
	var authorization string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":"msg-trim","status":"accepted"}`))
	}))
	defer server.Close()
	client, err := NewWAClient(server.URL, "  test-key \n")
	if err != nil {
		t.Fatal(err)
	}
	client.httpClient = server.Client()
	if _, err := client.SendOTP(context.Background(), "967712345678", "654321"); err != nil {
		t.Fatal(err)
	}
	if authorization != "Bearer test-key" {
		t.Fatalf("API key was not normalized: %q", authorization)
	}
}
