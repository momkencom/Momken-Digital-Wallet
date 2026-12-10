package reconciliation

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWhatsAppSenderUsesMomkenMessagesAPI(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("unexpected request %s", r.URL)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["to"] != "967712345678" || body["channel"] != "reconciliation_alert" || !strings.Contains(body["message"], "REF-1") {
			t.Errorf("unexpected payload: %#v", body)
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"wa-1","status":"accepted"}`)
	}))
	defer server.Close()
	s, err := NewWhatsAppNotificationSender(server.URL, "test-key", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.Send(context.Background(), DeliveryJob{ID: "d1", Channel: ChannelWhatsApp, Address: "967712345678", Reference: "REF-1", Finding: FindingAmountMismatch, Severity: AlertCritical})
	if err != nil || id != "wa-1" {
		t.Fatalf("id=%q err=%v", id, err)
	}
}
func TestWhatsAppSenderClassifiesUnavailableAsTemporary(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer server.Close()
	s, _ := NewWhatsAppNotificationSender(server.URL, "key", server.Client())
	_, err := s.Send(context.Background(), DeliveryJob{Channel: ChannelWhatsApp, Address: "967712345678"})
	if err == nil || !strings.Contains(err.Error(), ErrDeliveryTemporary.Error()) {
		t.Fatalf("expected temporary error, got %v", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestWebhookSenderSignsBodyAndDisablesRedirects(t *testing.T) {
	s, err := NewWebhookNotificationSender("a sufficiently long test webhook secret", &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		body, _ := io.ReadAll(r.Body)
		mac := hmac.New(sha256.New, []byte("a sufficiently long test webhook secret"))
		mac.Write(body)
		if r.Header.Get("X-Momken-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
			t.Error("invalid HMAC")
		}
		if r.Header.Get("Idempotency-Key") != "d1" {
			t.Error("missing idempotency key")
		}
		return &http.Response{StatusCode: http.StatusNoContent, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	s.resolver = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("93.184.216.34")}, nil }
	_, err = s.Send(context.Background(), DeliveryJob{ID: "d1", Channel: ChannelWebhook, Address: "https://hooks.example.com/hook", Reference: "REF-1", Severity: AlertHigh})
	if err != nil {
		t.Fatal(err)
	}
}

func TestWebhookSenderRejectsPrivateAndLoopbackTargets(t *testing.T) {
	s, _ := NewWebhookNotificationSender("a sufficiently long test webhook secret", http.DefaultClient)
	for _, address := range []string{"https://127.0.0.1/hook", "https://localhost/hook", "http://example.com/hook"} {
		if _, err := s.Send(context.Background(), DeliveryJob{Channel: ChannelWebhook, Address: address}); err == nil {
			t.Errorf("accepted unsafe URL %s", address)
		}
	}
}
func TestWebhookSenderTreatsServerErrorsAsTemporary(t *testing.T) {
	s, _ := NewWebhookNotificationSender("a sufficiently long test webhook secret", &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusBadGateway, Header: make(http.Header), Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})})
	s.resolver = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("93.184.216.34")}, nil }
	_, err := s.Send(context.Background(), DeliveryJob{ID: "d", Channel: ChannelWebhook, Address: "https://hooks.example.com"})
	if err == nil || !strings.Contains(err.Error(), ErrDeliveryTemporary.Error()) {
		t.Fatalf("expected temporary error, got %v", err)
	}
}

func TestWebhookSenderDoesNotFollowRedirects(t *testing.T) {
	s, _ := NewWebhookNotificationSender("a sufficiently long test webhook secret", &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": []string{"https://other.example/hook"}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})})
	s.resolver = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("93.184.216.34")}, nil }
	_, err := s.Send(context.Background(), DeliveryJob{ID: "d", Channel: ChannelWebhook, Address: "https://hooks.example.com"})
	if !errors.Is(err, ErrDeliveryPermanent) {
		t.Fatalf("redirect should be permanent rejection, got %v", err)
	}
}
func TestSMTPNotificationSenderRejectsIncompleteConfiguration(t *testing.T) {
	if _, err := NewSMTPNotificationSender(SMTPConfig{}); err == nil {
		t.Fatal("expected incomplete SMTP config rejection")
	}
}
func TestCompositeNotificationSenderRejectsUnconfiguredChannel(t *testing.T) {
	_, err := (CompositeNotificationSender{}).Send(context.Background(), DeliveryJob{Channel: ChannelEmail})
	if !errors.Is(err, ErrDeliveryPermanent) {
		t.Fatalf("expected permanent failure, got %v", err)
	}
}

func TestWebhookSenderRejectsSpecialPurposeResolvedAddresses(t *testing.T) {
	s, _ := NewWebhookNotificationSender("a sufficiently long test webhook secret", &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		t.Fatal("unsafe destination reached transport")
		return nil, nil
	})})
	for _, ip := range []string{"100.64.0.1", "192.0.2.1", "198.18.0.1", "2001:db8::1"} {
		s.resolver = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP(ip)}, nil }
		if _, err := s.Send(context.Background(), DeliveryJob{ID: "d", Channel: ChannelWebhook, Address: "https://hooks.example.com"}); !errors.Is(err, ErrDeliveryPermanent) {
			t.Errorf("accepted special-purpose IP %s: %v", ip, err)
		}
	}
}

func TestWhatsAppSenderTrimsConfiguredAPIKey(t *testing.T) {
	var authorization string
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"id":"wa-trim","status":"accepted"}`)
	}))
	defer server.Close()
	sender, err := NewWhatsAppNotificationSender(server.URL, "  test-key \n", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sender.Send(context.Background(), DeliveryJob{ID: "d-trim", Channel: ChannelWhatsApp, Address: "967712345678"}); err != nil {
		t.Fatal(err)
	}
	if authorization != "Bearer test-key" {
		t.Fatalf("API key was not normalized: %q", authorization)
	}
}
