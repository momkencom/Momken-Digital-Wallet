package phoneverification

import (
	"context"
	"encoding/json"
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
	if err != ErrProviderUnavailable {
		t.Fatalf("expected unavailable provider, got %v", err)
	}
}
