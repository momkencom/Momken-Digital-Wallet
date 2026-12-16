package phoneverification

import (
	"context"
	"testing"
)

func TestDevelopmentDemoSenderReturnsConfiguredCodeWithoutExternalDelivery(t *testing.T) {
	sender := NewDevelopmentDemoSender("246810")
	if got := sender.DevelopmentOTPCode(); got != "246810" {
		t.Fatalf("DevelopmentOTPCode() = %q, want configured code", got)
	}
	messageID, err := sender.SendOTP(context.Background(), "967777000001", "246810")
	if err != nil {
		t.Fatalf("SendOTP() error = %v", err)
	}
	if messageID != "development-demo" {
		t.Fatalf("SendOTP() message ID = %q", messageID)
	}
}

func TestDevelopmentDemoSenderRejectsInvalidCode(t *testing.T) {
	sender := NewDevelopmentDemoSender("123")
	if _, err := sender.SendOTP(context.Background(), "967777000001", "123"); err == nil {
		t.Fatal("SendOTP() accepted invalid demo code")
	}
}
