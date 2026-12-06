package phoneverification

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type fakeStore struct {
	challenge    Challenge
	createErr    error
	verifyErr    error
	verified     bool
	verifiedHash string
	failed       bool
	unknown      bool
}

func (s *fakeStore) CreateChallenge(_ context.Context, c Challenge) error {
	if s.createErr != nil {
		return s.createErr
	}
	s.challenge = c
	return nil
}
func (s *fakeStore) MarkAccepted(_ context.Context, id, messageID string) error {
	s.challenge.Status = StatusAccepted
	s.challenge.ProviderMessageID = messageID
	return nil
}
func (s *fakeStore) MarkFailed(_ context.Context, id string) error {
	s.failed = true
	s.challenge.Status = StatusFailed
	return nil
}
func (s *fakeStore) MarkUnknown(_ context.Context, id, messageID string) error {
	s.unknown = true
	s.challenge.Status = StatusUnknown
	return nil
}
func (s *fakeStore) VerifyChallenge(_ context.Context, userID, phone, codeHash string, now time.Time) error {
	if s.verifyErr != nil {
		return s.verifyErr
	}
	s.verifiedHash = codeHash
	s.verified = true
	return nil
}

type fakeSender struct {
	phone, code string
	messageID   string
	err         error
}

func (s *fakeSender) SendOTP(_ context.Context, phone, code string) (string, error) {
	s.phone = phone
	s.code = code
	return s.messageID, s.err
}

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

func TestRequestOTPNormalizesYemenMobileAndNeverReturnsCode(t *testing.T) {
	store := &fakeStore{}
	sender := &fakeSender{messageID: "wa-msg-1"}
	svc := NewService(store, sender, []byte("0123456789abcdef0123456789abcdef"), fixedClock{time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)})
	got, err := svc.Request(context.Background(), "user-1", "712345678")
	if err != nil {
		t.Fatal(err)
	}
	if sender.phone != "967712345678" || len(sender.code) != 6 {
		t.Fatalf("unexpected WA send: phone=%q code=%q", sender.phone, sender.code)
	}
	if got.ChallengeID == "" || got.ExpiresAt.IsZero() {
		t.Fatalf("missing challenge metadata: %+v", got)
	}
	encoded, _ := json.Marshal(got)
	var response map[string]any
	_ = json.Unmarshal(encoded, &response)
	if _, exists := response["code"]; exists {
		t.Fatal("OTP must never be returned to the client")
	}
	if store.challenge.CodeHash == sender.code || store.challenge.CodeHash == "" {
		t.Fatal("only a keyed hash may be stored")
	}
	if store.challenge.Phone != "+967712345678" || store.challenge.Status != StatusAccepted || got.DeliveryStatus != StatusAccepted {
		t.Fatalf("unexpected persisted challenge: %+v", store.challenge)
	}
}

func TestRequestOTPRejectsNonYemenMobile(t *testing.T) {
	store := &fakeStore{}
	sender := &fakeSender{}
	svc := NewService(store, sender, []byte("0123456789abcdef0123456789abcdef"), nil)
	if _, err := svc.Request(context.Background(), "user-1", "123456789012"); !errors.Is(err, ErrInvalidPhone) {
		t.Fatalf("expected invalid Yemen mobile, got %v", err)
	}
	if sender.phone != "" {
		t.Fatal("invalid phone must not be sent")
	}
}

func TestRequestOTPMarksDeliveryFailureAndDoesNotReturnCode(t *testing.T) {
	store := &fakeStore{}
	sender := &fakeSender{err: ErrProviderUnavailable}
	svc := NewService(store, sender, []byte("0123456789abcdef0123456789abcdef"), nil)
	got, err := svc.Request(context.Background(), "user-1", "712345678")
	if !errors.Is(err, ErrDeliveryUnavailable) || got.ChallengeID != "" {
		t.Fatalf("expected safe delivery error, got %+v %v", got, err)
	}
	if !store.failed {
		t.Fatal("failed delivery challenge must be marked failed")
	}
}

func TestVerifyOTPRejectsIncorrectCode(t *testing.T) {
	store := &fakeStore{verifyErr: ErrInvalidCode}
	svc := NewService(store, &fakeSender{}, []byte("0123456789abcdef0123456789abcdef"), nil)
	if err := svc.Verify(context.Background(), "user-1", "712345678", "123456"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("expected invalid code, got %v", err)
	}
}

func TestVerifyOTPRequiresSixDigits(t *testing.T) {
	store := &fakeStore{}
	svc := NewService(store, &fakeSender{}, []byte("0123456789abcdef0123456789abcdef"), nil)
	if err := svc.Verify(context.Background(), "user-1", "712345678", "12345"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("expected invalid code, got %v", err)
	}
	if store.verified {
		t.Fatal("invalid code must not verify phone")
	}
}

func TestVerifyPassesOnlyHMACToPersistence(t *testing.T) {
	store := &fakeStore{}
	secret := []byte("0123456789abcdef0123456789abcdef")
	svc := NewService(store, &fakeSender{}, secret, nil)
	if err := svc.Verify(context.Background(), "user-1", "712345678", "654321"); err != nil {
		t.Fatal(err)
	}
	if store.verifiedHash == "654321" || store.verifiedHash == "" {
		t.Fatal("raw OTP must never reach persistence")
	}
}

func TestRequestOTPKeepsAmbiguousProviderOutcomeVerifiable(t *testing.T) {
	store := &fakeStore{}
	sender := &fakeSender{err: ErrProviderOutcomeUnknown}
	svc := NewService(store, sender, []byte("0123456789abcdef0123456789abcdef"), nil)
	got, err := svc.Request(context.Background(), "user-1", "712345678")
	if err != nil || got.DeliveryStatus != StatusUnknown || got.ChallengeID == "" {
		t.Fatalf("expected pending challenge for uncertain send, got %+v %v", got, err)
	}
	if !store.unknown || store.challenge.Status != StatusUnknown {
		t.Fatal("ambiguous delivery must remain eligible for verification but be marked unknown")
	}
}
