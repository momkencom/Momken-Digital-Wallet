package phoneverification

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type fakeStore struct {
	challenge           Challenge
	verifiedChallengeID string
	createErr           error
	verifyErr           error
	verified            bool
	verifiedHash        string
	verifiedPurpose     string
	failed              bool
	unknown             bool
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
func (s *fakeStore) VerifyChallenge(_ context.Context, challengeID, userID, phone, purpose, codeHash string, now time.Time) error {
	s.verifiedChallengeID = challengeID
	if challengeID == "" || challengeID != s.challenge.ID || s.challenge.Status != StatusAccepted || (s.challenge.Purpose != "" && s.challenge.Purpose != purpose) {
		return ErrInvalidCode
	}
	if s.verifyErr != nil {
		return s.verifyErr
	}
	s.verifiedHash = codeHash
	s.verifiedPurpose = purpose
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
	if err := svc.Verify(context.Background(), store.challenge.ID, "user-1", "712345678", "123456"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("expected invalid code, got %v", err)
	}
}

func TestVerifyOTPRequiresSixDigits(t *testing.T) {
	store := &fakeStore{}
	svc := NewService(store, &fakeSender{}, []byte("0123456789abcdef0123456789abcdef"), nil)
	if err := svc.Verify(context.Background(), "challenge-1", "user-1", "712345678", "12345"); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("expected invalid code, got %v", err)
	}
	if store.verified {
		t.Fatal("invalid code must not verify phone")
	}
}

func TestVerifyPassesOnlyHMACToPersistence(t *testing.T) {
	store := &fakeStore{challenge: Challenge{ID: "challenge-1", Status: StatusAccepted}}
	secret := []byte("0123456789abcdef0123456789abcdef")
	svc := NewService(store, &fakeSender{}, secret, nil)
	if err := svc.Verify(context.Background(), "challenge-1", "user-1", "712345678", "654321"); err != nil {
		t.Fatal(err)
	}
	if store.verifiedHash == "654321" || store.verifiedHash == "" {
		t.Fatal("raw OTP must never reach persistence")
	}
}

func TestRequestLoginCreatesPurposeBoundChallenge(t *testing.T) {
	store := &fakeStore{}
	sender := &fakeSender{messageID: "login-message"}
	svc := NewService(store, sender, []byte("0123456789abcdef0123456789abcdef"), nil)
	challenge, err := svc.RequestLogin(context.Background(), "user-1", "712345678")
	if err != nil {
		t.Fatal(err)
	}
	if challenge.ChallengeID == "" || challenge.DeliveryStatus != StatusAccepted || store.challenge.Purpose != PurposeLogin {
		t.Fatalf("login request did not create a login-purpose challenge: result=%+v stored=%+v", challenge, store.challenge)
	}
	if store.challenge.CodeHash == sender.code || store.challenge.CodeHash == "" {
		t.Fatal("verification code must be persisted only as a purpose-bound HMAC")
	}
}

func TestVerifyLoginBindsCodeToLoginPurposeAndChallengeID(t *testing.T) {
	store := &fakeStore{challenge: Challenge{ID: "login-challenge", Purpose: PurposeLogin, Status: StatusAccepted}}
	svc := NewService(store, &fakeSender{}, []byte("0123456789abcdef0123456789abcdef"), nil)
	if err := svc.VerifyLogin(context.Background(), "login-challenge", "user-1", "712345678", "123456"); err != nil {
		t.Fatal(err)
	}
	if store.verifiedPurpose != PurposeLogin || store.verifiedChallengeID != "login-challenge" {
		t.Fatalf("login verification was not bound to its challenge purpose: purpose=%q id=%q", store.verifiedPurpose, store.verifiedChallengeID)
	}
}

func TestPhoneVerificationPurposeCannotBeUsedAsLoginPurpose(t *testing.T) {
	store := &fakeStore{challenge: Challenge{ID: "phone-challenge", Purpose: PurposePhoneVerification, Status: StatusAccepted}}
	svc := NewService(store, &fakeSender{}, []byte("0123456789abcdef0123456789abcdef"), nil)
	if err := svc.VerifyLogin(context.Background(), "phone-challenge", "user-1", "712345678", "123456"); !errors.Is(err, auth.ErrInvalidMFAChallenge) {
		t.Fatalf("phone-verification challenge must not authenticate a login: %v", err)
	}
	if store.verified {
		t.Fatal("wrong-purpose challenge must not be consumed")
	}
}

func TestRequestOTPKeepsAmbiguousProviderOutcomeUnverifiable(t *testing.T) {
	store := &fakeStore{}
	sender := &fakeSender{err: ErrProviderOutcomeUnknown}
	svc := NewService(store, sender, []byte("0123456789abcdef0123456789abcdef"), nil)
	got, err := svc.Request(context.Background(), "user-1", "712345678")
	if err != nil || got.DeliveryStatus != StatusUnknown || got.ChallengeID == "" {
		t.Fatalf("expected pending challenge for uncertain send, got %+v %v", got, err)
	}
	if !store.unknown || store.challenge.Status != StatusUnknown {
		t.Fatal("ambiguous delivery must be marked unknown")
	}
	if err := svc.Verify(context.Background(), got.ChallengeID, "user-1", "712345678", sender.code); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("OTP with uncertain delivery must not be verifiable: %v", err)
	}
	if store.verified {
		t.Fatal("uncertain delivery challenge must not be consumed")
	}
}

func TestLoginVerificationRequiresExactChallengeID(t *testing.T) {
	store := &fakeStore{challenge: Challenge{ID: "challenge-current", Purpose: PurposeLogin, Status: StatusAccepted}}
	svc := NewService(store, &fakeSender{}, []byte("0123456789abcdef0123456789abcdef"), nil)
	if err := svc.VerifyLogin(context.Background(), "challenge-other", "user-1", "712345678", "123456"); !errors.Is(err, auth.ErrInvalidMFAChallenge) {
		t.Fatalf("expected challenge mismatch rejection, got %v", err)
	}
	if store.verified {
		t.Fatal("mismatched challenge must not be consumed")
	}
}

func TestPasswordRecoveryOTPUsesDistinctPurposeAndChallenge(t *testing.T) {
	store := &fakeStore{}
	sender := &fakeSender{messageID: "recovery-message"}
	service := NewService(store, sender, []byte("0123456789abcdef0123456789abcdef"), fixedClock{time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)})
	challenge, err := service.RequestPasswordRecovery(context.Background(), "user-1", "712345678")
	if err != nil {
		t.Fatal(err)
	}
	if challenge.ChallengeID == "" || store.challenge.Purpose != PurposePasswordRecovery {
		t.Fatalf("password recovery must use a dedicated purpose: %+v %+v", challenge, store.challenge)
	}
	if err := service.VerifyPasswordRecovery(context.Background(), challenge.ChallengeID, "user-1", "712345678", sender.code); err != nil {
		t.Fatal(err)
	}
	if store.verifiedPurpose != PurposePasswordRecovery || store.verifiedChallengeID != challenge.ChallengeID {
		t.Fatalf("recovery OTP was not bound to the recovery challenge: purpose=%s id=%s", store.verifiedPurpose, store.verifiedChallengeID)
	}
}

func TestLoginOTPCannotBeUsedForPasswordRecovery(t *testing.T) {
	store := &fakeStore{challenge: Challenge{ID: "login-challenge", Purpose: PurposeLogin}}
	service := NewService(store, &fakeSender{}, []byte("0123456789abcdef0123456789abcdef"), nil)
	if err := service.VerifyPasswordRecovery(context.Background(), "login-challenge", "user-1", "712345678", "123456"); !errors.Is(err, auth.ErrInvalidMFAChallenge) {
		t.Fatalf("login challenge must not reset a password: %v", err)
	}
	if store.verified {
		t.Fatal("wrong-purpose challenge must not be consumed")
	}
}

func TestRequestPreservesSafeProviderHTTPRejectionDetails(t *testing.T) {
	store := &fakeStore{}
	providerErr := &ProviderHTTPError{StatusCode: http.StatusForbidden, Code: "insufficient_scope"}
	sender := &fakeSender{err: errors.Join(ErrProviderConfig, providerErr)}
	svc := NewService(store, sender, []byte("0123456789abcdef0123456789abcdef"), nil)
	_, err := svc.Request(context.Background(), "user-1", "712345678")
	var got *ProviderHTTPError
	if !errors.As(err, &got) {
		t.Fatalf("expected provider rejection details to survive service mapping, got %v", err)
	}
	if got.StatusCode != http.StatusForbidden || got.Code != "insufficient_scope" {
		t.Fatalf("unexpected provider rejection details: %+v", got)
	}
	if !errors.Is(err, ErrDeliveryUnavailable) || !store.failed {
		t.Fatalf("delivery failure must remain classified and challenge marked failed: err=%v failed=%t", err, store.failed)
	}
}

func TestDevelopmentDemoCodeIsUsedOnlyByDevelopmentDemoSender(t *testing.T) {
	store := &fakeStore{}
	secret := []byte("0123456789abcdef0123456789abcdef")
	svc := NewService(store, NewDevelopmentDemoSender("246810"), secret, nil)
	result, err := svc.RequestLogin(context.Background(), "demo-user", "777000001")
	if err != nil {
		t.Fatal(err)
	}
	if result.DeliveryStatus != StatusAccepted || store.challenge.Status != StatusAccepted {
		t.Fatalf("demo challenge was not accepted: result=%+v challenge=%+v", result, store.challenge)
	}
	wantHash := svc.codeHash("demo-user", "+967777000001", PurposeLogin, "246810")
	if store.challenge.CodeHash != wantHash {
		t.Fatal("demo challenge did not persist the keyed hash of the configured code")
	}
	if err := svc.VerifyLogin(context.Background(), result.ChallengeID, "demo-user", "777000001", "246810"); err != nil {
		t.Fatalf("configured development OTP did not verify: %v", err)
	}
}
