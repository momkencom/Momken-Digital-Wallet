package reconciliation

import (
	"testing"
	"time"
)

func TestDeliveryBackoffIsBoundedAndDeterministic(t *testing.T) {
	base := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	want := []time.Duration{time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 30 * time.Minute, 30 * time.Minute}
	for i, expected := range want {
		if got := DeliveryRetryAt(base, i+1); !got.Equal(base.Add(expected)) {
			t.Fatalf("attempt %d: got %s want %s", i+1, got, base.Add(expected))
		}
	}
}

func TestValidateNotificationRecipient(t *testing.T) {
	cases := []struct {
		channel, value string
		ok             bool
	}{
		{"whatsapp", "967712345678", true}, {"whatsapp", "+967712345678", false}, {"email", "ops@example.com", true}, {"email", "not-an-email", false},
		{"webhook", "https://hooks.example.com/wallet", true}, {"webhook", "http://hooks.example.com", false}, {"webhook", "https://user:pass@example.com/hook", false}, {"sms", "123", false},
	}
	for _, tc := range cases {
		err := ValidateNotificationRecipient(tc.channel, tc.value)
		if (err == nil) != tc.ok {
			t.Errorf("channel=%s value=%q err=%v expected valid=%v", tc.channel, tc.value, err, tc.ok)
		}
	}
}

func TestNotificationIdempotencyKeyIsStable(t *testing.T) {
	a := NotificationID("alert-1", "recipient-1", "whatsapp")
	b := NotificationID("alert-1", "recipient-1", "whatsapp")
	if a == "" || a != b {
		t.Fatalf("idempotency key unstable: %q %q", a, b)
	}
	if a == NotificationID("alert-1", "recipient-2", "whatsapp") {
		t.Fatal("different recipient collided")
	}
}

func TestSeverityThresholdIncludesOnlyEqualOrMoreSevere(t *testing.T) {
	if !severityMeetsMinimum(AlertCritical, AlertHigh) || !severityMeetsMinimum(AlertHigh, AlertHigh) || severityMeetsMinimum(AlertMedium, AlertHigh) || severityMeetsMinimum(AlertCritical, "unknown") {
		t.Fatal("severity threshold policy is incorrect")
	}
}
