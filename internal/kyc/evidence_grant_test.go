package kyc

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestAuthenticatedSubmissionIssuesEvidenceUploadGrant(t *testing.T) {
	store := &fakeStore{}
	service := NewService(store, strings.Repeat("e", 32), strings.Repeat("h", 32))
	service.now = func() time.Time {
		return time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	}
	expiry := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	got, err := service.Submit(context.Background(), SubmitRequest{
		UserID: "customer-1", LegalName: "Test Customer", DateOfBirth: "1995-01-01",
		DocumentType: "passport", IssuingCountry: "YE", DocumentNumber: "123456789",
		DocumentExpiryDate: &expiry, ConsentVersion: ConsentVersionV1, Consented: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.EvidenceUploadToken == "" {
		t.Fatal("authenticated KYC submission must return a one-time evidence upload grant")
	}
}
