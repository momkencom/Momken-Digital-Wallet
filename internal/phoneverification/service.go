package phoneverification

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/recipients"
)

var (
	ErrInvalidPhone           = errors.New("invalid Yemen mobile number")
	ErrInvalidCode            = errors.New("invalid or expired verification code")
	ErrRateLimited            = errors.New("verification request rate limited")
	ErrDeliveryUnavailable    = errors.New("verification delivery unavailable")
	ErrProviderUnavailable    = errors.New("WhatsApp provider unavailable")
	ErrProviderOutcomeUnknown = errors.New("WhatsApp send outcome unknown")
	ErrPhoneAlreadyInUse      = errors.New("phone number already belongs to another account")
)

const (
	StatusSending            = "sending"
	StatusAccepted           = "accepted"
	StatusFailed             = "failed"
	StatusUnknown            = "unknown"
	PurposePhoneVerification = "phone_verification"
	PurposeLogin             = "login"
	PurposePasswordRecovery  = "password_recovery"\n\tPurposePreAuthLogin      = "pre_auth_login"
	CodeTTL                  = 5 * time.Minute
)

type Challenge struct {
	ID                string
	UserID            string
	Phone             string
	Purpose           string
	CodeHash          string
	Status            string
	ProviderMessageID string
	CreatedAt         time.Time
	ExpiresAt         time.Time
}

type Store interface {
	CreateChallenge(context.Context, Challenge) error
	MarkAccepted(context.Context, string, string) error
	MarkFailed(context.Context, string) error
	MarkUnknown(context.Context, string, string) error
	VerifyChallenge(context.Context, string, string, string, string, string, time.Time) error
}
type Sender interface {
	SendOTP(context.Context, string, string) (string, error)
}
type developmentDemoCodeProvider interface {
	DevelopmentOTPCode() string
}
type Clock interface{ Now() time.Time }
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }

type Service struct {
	store  Store
	sender Sender
	secret []byte
	clock  Clock
}
type RequestResult struct {
	ChallengeID    string    `json:"challenge_id"`
	DeliveryStatus string    `json:"delivery_status"`
	ExpiresAt      time.Time `json:"expires_at"`
	ResendAfter    time.Time `json:"resend_after"`
}

func NewService(store Store, sender Sender, secret []byte, clock Clock) *Service {
	if clock == nil {
		clock = systemClock{}
	}
	return &Service{store: store, sender: sender, secret: append([]byte(nil), secret...), clock: clock}
}

func (s *Service) Request(ctx context.Context, userID, rawPhone string) (RequestResult, error) {
	return s.request(ctx, userID, rawPhone, PurposePhoneVerification)
}

func (s *Service) RequestLogin(ctx context.Context, userID, rawPhone string) (auth.PhoneLoginChallenge, error) {
	result, err := s.request(ctx, userID, rawPhone, PurposeLogin)
	if errors.Is(err, ErrRateLimited) {
		return auth.PhoneLoginChallenge{}, auth.ErrMFARateLimited
	}
	if errors.Is(err, ErrDeliveryUnavailable) || errors.Is(err, ErrInvalidPhone) {
		return auth.PhoneLoginChallenge{}, fmt.Errorf("%w: %w", auth.ErrMFAUnavailable, err)
	}
	if err != nil {
		return auth.PhoneLoginChallenge{}, err
	}
	return auth.PhoneLoginChallenge{ChallengeID: result.ChallengeID, DeliveryStatus: result.DeliveryStatus, ExpiresAt: result.ExpiresAt, ResendAfter: result.ResendAfter}, nil
}

func (s *Service) RequestPasswordRecovery(ctx context.Context, userID, rawPhone string) (auth.PhoneLoginChallenge, error) {
	result, err := s.request(ctx, userID, rawPhone, PurposePasswordRecovery)
	if errors.Is(err, ErrRateLimited) {
		return auth.PhoneLoginChallenge{}, auth.ErrMFARateLimited
	}
	if errors.Is(err, ErrDeliveryUnavailable) || errors.Is(err, ErrInvalidPhone) {
		return auth.PhoneLoginChallenge{}, auth.ErrMFAUnavailable
	}
	if err != nil {
		return auth.PhoneLoginChallenge{}, err
	}
	return auth.PhoneLoginChallenge{ChallengeID: result.ChallengeID, DeliveryStatus: result.DeliveryStatus, ExpiresAt: result.ExpiresAt, ResendAfter: result.ResendAfter}, nil
}

func (s *Service) VerifyPasswordRecovery(ctx context.Context, challengeID, userID, rawPhone, code string) error {
	if s == nil || s.store == nil || len(s.secret) < 32 || strings.TrimSpace(userID) == "" || strings.TrimSpace(challengeID) == "" {
		return auth.ErrInvalidMFAChallenge
	}
	identifier, err := recipients.NormalizeIdentifier(rawPhone)
	if err != nil || identifier.Type != recipients.IdentifierMobile || len(code) != 6 {
		return auth.ErrInvalidMFAChallenge
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return auth.ErrInvalidMFAChallenge
		}
	}
	err = s.store.VerifyChallenge(ctx, challengeID, userID, identifier.Value, PurposePasswordRecovery, s.codeHash(userID, identifier.Value, PurposePasswordRecovery, code), s.clock.Now().UTC())
	if errors.Is(err, ErrInvalidCode) {
		return auth.ErrInvalidMFAChallenge
	}
	return err
}

func (s *Service) request(ctx context.Context, userID, rawPhone, purpose string) (RequestResult, error) {
	if s == nil || s.store == nil || s.sender == nil || len(s.secret) < 32 || strings.TrimSpace(userID) == "" {
		return RequestResult{}, ErrDeliveryUnavailable
	}
	identifier, err := recipients.NormalizeIdentifier(rawPhone)
	if err != nil || identifier.Type != recipients.IdentifierMobile {
		return RequestResult{}, ErrInvalidPhone
	}
	var code string
	if demo, ok := s.sender.(developmentDemoCodeProvider); ok {
		code = demo.DevelopmentOTPCode()
		if !isSixDigitCode(code) {
			return RequestResult{}, ErrDeliveryUnavailable
		}
	} else {
		code, err = generateCode()
		if err != nil {
			return RequestResult{}, fmt.Errorf("generate verification code: %w", err)
		}
	}
	id, err := randomID()
	if err != nil {
		return RequestResult{}, fmt.Errorf("generate challenge id: %w", err)
	}
	now := s.clock.Now().UTC()
	challenge := Challenge{ID: id, UserID: userID, Phone: identifier.Value, Purpose: purpose, CodeHash: s.codeHash(userID, identifier.Value, purpose, code), Status: StatusSending, CreatedAt: now, ExpiresAt: now.Add(CodeTTL)}
	if err := s.store.CreateChallenge(ctx, challenge); err != nil {
		return RequestResult{}, err
	}
	messageID, sendErr := s.sender.SendOTP(ctx, strings.TrimPrefix(identifier.Value, "+"), code)
	if errors.Is(sendErr, ErrProviderOutcomeUnknown) {
		_ = s.store.MarkUnknown(ctx, id, "")
		return RequestResult{ChallengeID: id, DeliveryStatus: StatusUnknown, ExpiresAt: challenge.ExpiresAt, ResendAfter: now.Add(time.Minute)}, nil
	}
	if sendErr != nil {
		_ = s.store.MarkFailed(ctx, id)
		return RequestResult{}, fmt.Errorf("%w: %w", ErrDeliveryUnavailable, sendErr)
	}
	if err := s.store.MarkAccepted(ctx, id, messageID); err != nil {
		_ = s.store.MarkUnknown(ctx, id, messageID)
		return RequestResult{ChallengeID: id, DeliveryStatus: StatusUnknown, ExpiresAt: challenge.ExpiresAt, ResendAfter: now.Add(time.Minute)}, nil
	}
	return RequestResult{ChallengeID: id, DeliveryStatus: StatusAccepted, ExpiresAt: challenge.ExpiresAt, ResendAfter: now.Add(time.Minute)}, nil
}

func (s *Service) Verify(ctx context.Context, challengeID, userID, rawPhone, code string) error {
	if s == nil || s.store == nil || len(s.secret) < 32 || strings.TrimSpace(userID) == "" || strings.TrimSpace(challengeID) == "" {
		return ErrInvalidCode
	}
	identifier, err := recipients.NormalizeIdentifier(rawPhone)
	if err != nil || identifier.Type != recipients.IdentifierMobile || len(code) != 6 {
		return ErrInvalidCode
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return ErrInvalidCode
		}
	}
	// The database performs a row-locked, single-use comparison and increments
	// the attempt counter atomically to prevent parallel guesses.
	return s.store.VerifyChallenge(ctx, challengeID, userID, identifier.Value, PurposePhoneVerification, s.codeHash(userID, identifier.Value, PurposePhoneVerification, code), s.clock.Now().UTC())
}

func (s *Service) VerifyLogin(ctx context.Context, challengeID, userID, rawPhone, code string) error {
	if s == nil || s.store == nil || len(s.secret) < 32 || strings.TrimSpace(userID) == "" {
		return ErrInvalidCode
	}
	identifier, err := recipients.NormalizeIdentifier(rawPhone)
	if err != nil || identifier.Type != recipients.IdentifierMobile || len(code) != 6 {
		return ErrInvalidCode
	}
	for _, r := range code {
		if r < '0' || r > '9' {
			return ErrInvalidCode
		}
	}
	err = s.store.VerifyChallenge(ctx, challengeID, userID, identifier.Value, PurposeLogin, s.codeHash(userID, identifier.Value, PurposeLogin, code), s.clock.Now().UTC())
	if errors.Is(err, ErrInvalidCode) {
		return auth.ErrInvalidMFAChallenge
	}
	return err
}

func (s *Service) codeHash(userID, phone, purpose, code string) string {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = mac.Write([]byte(userID + "\x00" + phone + "\x00" + purpose + "\x00" + code))
	return hex.EncodeToString(mac.Sum(nil))
}
func generateCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}
func randomID() (string, error) {
	b := make([]byte, 18)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func isSixDigitCode(value string) bool {
	if len(value) != 6 { return false }
	for _, r := range value { if r < '0' || r > '9' { return false } }
	return true
}


// PreAuthChallenge is deliberately independent of wallet_users. A phone that
// is not yet registered can prove possession without acquiring an identity.
type PreAuthChallenge struct {
	ID                string
	Phone             string
	CodeHash          string
	Status            string
	ProviderMessageID string
	CreatedAt         time.Time
	ExpiresAt         time.Time
}

type PreAuthStore interface {
	CreatePreAuthChallenge(context.Context, PreAuthChallenge) error
	MarkPreAuthAccepted(context.Context, string, string) error
	MarkPreAuthFailed(context.Context, string) error
	MarkPreAuthUnknown(context.Context, string, string) error
	VerifyPreAuthChallenge(context.Context, string, string, string, time.Time) error
}

// RequestPreAuthLogin sends a phone-bound OTP without looking up or creating a
// wallet user. The same response shape is used regardless of account existence.
func (s *Service) RequestPreAuthLogin(ctx context.Context, rawLocalPhone string) (RequestResult, error) {
	if s == nil || s.store == nil || s.sender == nil || len(s.secret) < 32 {
		return RequestResult{}, ErrDeliveryUnavailable
	}
	store, ok := s.store.(PreAuthStore)
	if !ok {
		return RequestResult{}, ErrDeliveryUnavailable
	}
	phone, err := recipients.NormalizeYemenLoginPhone(rawLocalPhone)
	if err != nil {
		return RequestResult{}, ErrInvalidPhone
	}
	code, err := generateCode()
	if err != nil {
		return RequestResult{}, fmt.Errorf("generate pre-auth verification code: %w", err)
	}
	id, err := randomID()
	if err != nil {
		return RequestResult{}, fmt.Errorf("generate pre-auth challenge id: %w", err)
	}
	now := s.clock.Now().UTC()
	challenge := PreAuthChallenge{
		ID: id, Phone: phone,
		CodeHash: s.codeHash("", phone, PurposePreAuthLogin, code),
		Status: StatusSending, CreatedAt: now, ExpiresAt: now.Add(CodeTTL),
	}
	if err := store.CreatePreAuthChallenge(ctx, challenge); err != nil {
		return RequestResult{}, err
	}
	messageID, sendErr := s.sender.SendOTP(ctx, strings.TrimPrefix(phone, "+"), code)
	if errors.Is(sendErr, ErrProviderOutcomeUnknown) {
		_ = store.MarkPreAuthUnknown(ctx, id, "")
		return RequestResult{ChallengeID:id, DeliveryStatus:StatusUnknown, ExpiresAt:challenge.ExpiresAt, ResendAfter:now.Add(time.Minute)}, nil
	}
	if sendErr != nil {
		_ = store.MarkPreAuthFailed(ctx, id)
		return RequestResult{}, fmt.Errorf("%w: %w", ErrDeliveryUnavailable, sendErr)
	}
	if err := store.MarkPreAuthAccepted(ctx, id, messageID); err != nil {
		_ = store.MarkPreAuthUnknown(ctx, id, messageID)
		return RequestResult{ChallengeID:id, DeliveryStatus:StatusUnknown, ExpiresAt:challenge.ExpiresAt, ResendAfter:now.Add(time.Minute)}, nil
	}
	return RequestResult{ChallengeID:id, DeliveryStatus:StatusAccepted, ExpiresAt:challenge.ExpiresAt, ResendAfter:now.Add(time.Minute)}, nil
}

// VerifyPreAuthLogin consumes the challenge atomically and returns only the
// normalized phone. Account resolution and session creation happen separately.
func (s *Service) VerifyPreAuthLogin(ctx context.Context, challengeID, rawLocalPhone, code string) (string, error) {
	if s == nil || s.store == nil || len(s.secret) < 32 || strings.TrimSpace(challengeID) == "" || !isSixDigitCode(code) {
		return "", ErrInvalidCode
	}
	store, ok := s.store.(PreAuthStore)
	if !ok {
		return "", ErrInvalidCode
	}
	phone, err := recipients.NormalizeYemenLoginPhone(rawLocalPhone)
	if err != nil {
		return "", ErrInvalidCode
	}
	hash := s.codeHash("", phone, PurposePreAuthLogin, code)
	if err := store.VerifyPreAuthChallenge(ctx, challengeID, phone, hash, s.clock.Now().UTC()); err != nil {
		return "", ErrInvalidCode
	}
	return phone, nil
}
