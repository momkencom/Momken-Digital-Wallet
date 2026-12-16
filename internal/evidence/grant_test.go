package evidence

import (
	"strings"
	"testing"
	"time"
)

func TestNewUploadGrantIsOpaqueBoundAndShortLived(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	grant, err := NewUploadGrant("case-123", "user-456", now, DefaultGrantTTL, DefaultGrantMaxUploads)
	if err != nil {
		t.Fatal(err)
	}
	if grant.CaseID != "case-123" || grant.UserID != "user-456" || grant.MaxUploads != 4 ||
		!grant.ExpiresAt.Equal(now.Add(DefaultGrantTTL)) {
		t.Fatalf("unexpected grant: %+v", grant)
	}
	if strings.Contains(grant.Token, "case-123") || strings.Contains(grant.Token, "user-456") {
		t.Fatal("grant token must not disclose identifiers")
	}
	hash, err := HashUploadGrantToken(grant.Token)
	if err != nil || hash != grant.TokenHash {
		t.Fatalf("token hash mismatch: %q %v", hash, err)
	}
	other, err := NewUploadGrant("case-123", "user-456", now, DefaultGrantTTL, DefaultGrantMaxUploads)
	if err != nil {
		t.Fatal(err)
	}
	if grant.Token == other.Token || grant.ID == other.ID || grant.TokenHash == other.TokenHash {
		t.Fatal("grant credentials and IDs must be unique")
	}
}

func TestNewUploadGrantRejectsUnsafeLimits(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		caseID, userID string
		ttl time.Duration
		max int16
	}{
		{"", "user", time.Minute, 1},
		{"case", "", time.Minute, 1},
		{"case", "user", 0, 1},
		{"case", "user", MaxGrantTTL + time.Second, 1},
		{"case", "user", time.Minute, 0},
		{"case", "user", time.Minute, 5},
	} {
		if _, err := NewUploadGrant(tc.caseID, tc.userID, now, tc.ttl, tc.max); err == nil {
			t.Errorf("unsafe grant parameters accepted: %+v", tc)
		}
	}
}

func TestHashUploadGrantTokenRejectsMalformedTokens(t *testing.T) {
	for _, token := range []string{"", "short", strings.Repeat("a", 43), strings.Repeat("x", 43), " " + strings.Repeat("a", 43)} {
		if _, err := HashUploadGrantToken(token); err == nil {
			t.Errorf("malformed token accepted: %q", token)
		}
	}
}
