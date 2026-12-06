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
	StatusSending  = "sending"
	StatusAccepted = "accepted"
	StatusFailed   = "failed"
	StatusUnknown  = "unknown"
	CodeTTL        = 5 * time.Minute
)

type Challenge struct {
	ID                string
	UserID            string
	Phone             string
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
	VerifyChallenge(context.Context, string, string, string, time.Time) error
}
type Sender interface {
	SendOTP(context.Context, string, string) (string, error)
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
	if s == nil || s.store == nil || s.sender == nil || len(s.secret) < 32 || strings.TrimSpace(userID) == "" {
		return RequestResult{}, ErrDeliveryUnavailable
	}
	identifier, err := recipients.NormalizeIdentifier(rawPhone)
	if err != nil || identifier.Type != recipients.IdentifierMobile {
		return RequestResult{}, ErrInvalidPhone
	}
	code, err := generateCode()
	if err != nil {
		return RequestResult{}, fmt.Errorf("generate verification code: %w", err)
	}
	id, err := randomID()
	if err != nil {
		return RequestResult{}, fmt.Errorf("generate challenge id: %w", err)
	}
	now := s.clock.Now().UTC()
	challenge := Challenge{ID: id, UserID: userID, Phone: identifier.Value, CodeHash: s.codeHash(userID, identifier.Value, code), Status: StatusSending, CreatedAt: now, ExpiresAt: now.Add(CodeTTL)}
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
		return RequestResult{}, ErrDeliveryUnavailable
	}
	if err := s.store.MarkAccepted(ctx, id, messageID); err != nil {
		_ = s.store.MarkUnknown(ctx, id, messageID)
		return RequestResult{ChallengeID: id, DeliveryStatus: StatusUnknown, ExpiresAt: challenge.ExpiresAt, ResendAfter: now.Add(time.Minute)}, nil
	}
	return RequestResult{ChallengeID: id, DeliveryStatus: StatusAccepted, ExpiresAt: challenge.ExpiresAt, ResendAfter: now.Add(time.Minute)}, nil
}

func (s *Service) Verify(ctx context.Context, userID, rawPhone, code string) error {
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
	// The database performs a row-locked, single-use comparison and increments
	// the attempt counter atomically to prevent parallel guesses.
	return s.store.VerifyChallenge(ctx, userID, identifier.Value, s.codeHash(userID, identifier.Value, code), s.clock.Now().UTC())
}

func (s *Service) codeHash(userID, phone, code string) string {
	mac := hmac.New(sha256.New, s.secret)
	_, _ = mac.Write([]byte(userID + "\x00" + phone + "\x00" + code))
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
