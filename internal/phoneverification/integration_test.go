package phoneverification

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"testing"
)

func TestPhoneOTPRequestIntegratesWithMomkenWhatsAppAPI(t *testing.T) {
	var sentCode string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
			t.Fatalf("unexpected WA request %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer momken_live_test" {
			t.Fatalf("unexpected auth header %q", r.Header.Get("Authorization"))
		}
		var body struct {
			To      string `json:"to"`
			Message string `json:"message"`
			Channel string `json:"channel"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body.To != "967712345678" || body.Channel != "device_pairing" {
			t.Fatalf("unexpected message routing: %+v", body)
		}
		match := regexp.MustCompile(`[0-9]{6}`).FindString(body.Message)
		if match == "" {
			t.Fatalf("OTP missing from message body %q", body.Message)
		}
		sentCode = match
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"id":"wa-message-123","status":"accepted"}`))
	}))
	defer server.Close()
	parsed, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewWAClient(parsed.String(), "momken_live_test")
	if err != nil {
		t.Fatal(err)
	}
	client.httpClient = server.Client()
	store := &fakeStore{}
	service := NewService(store, client, []byte("0123456789abcdef0123456789abcdef"), nil)
	result, err := service.Request(context.Background(), "customer-1", "712345678")
	if err != nil {
		t.Fatal(err)
	}
	if result.DeliveryStatus != StatusAccepted || result.ChallengeID == "" {
		t.Fatalf("unexpected request result %+v", result)
	}
	if store.challenge.Status != StatusAccepted || store.challenge.ProviderMessageID != "wa-message-123" {
		t.Fatalf("unexpected persisted challenge %+v", store.challenge)
	}
	if sentCode == "" || store.challenge.CodeHash == sentCode {
		t.Fatal("OTP must be sent but only an HMAC may be persisted")
	}
}
