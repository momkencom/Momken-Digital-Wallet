package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/recipients"
	"golang.org/x/crypto/argon2"
)

var (
	ErrEmailAlreadyRegistered    = errors.New("email already registered")
	ErrPhoneAlreadyRegistered    = errors.New("phone already registered")
	ErrInvalidCredentials        = errors.New("invalid email or password")
	ErrUnauthenticated           = errors.New("authentication required")
	ErrInvalidInput              = errors.New("invalid authentication input")
	ErrAlternateNumberTaken      = errors.New("alternate number is already in use")
	ErrAlternateNumberAlreadySet = errors.New("alternate number cannot be changed")
)

const (
	sessionTTL         = 12 * time.Hour
	phoneOTPSessionTTL = 5 * time.Minute
	refreshSessionTTL  = 30 * 24 * time.Hour
	argonMemory        = 19 * 1024
	argonIterations    = 2
	argonParallelism   = 1
	argonSaltLength    = 16
	argonKeyLength     = 32
)

type User struct {
	ID              string     `json:"id"`
	DisplayName     string     `json:"display_name"`
	Email           string     `json:"email"`
	Role            string     `json:"role"`
	Status          string     `json:"status"`
	AccountNumber   string     `json:"account_number,omitempty"`
	AlternateNumber string     `json:"alternate_number,omitempty"`
	PhoneE164       string     `json:"phone_e164,omitempty"`
	PhoneVerifiedAt *time.Time `json:"phone_verified_at,omitempty"`
	PasswordHash    string     `json:"-"`
	CreatedAt       time.Time  `json:"created_at"`
}
type Session struct {
	TokenHash        string
	RefreshTokenHash string
	FamilyID         string
	UserID           string
	ExpiresAt        time.Time
	RefreshExpiresAt time.Time
	RevokedAt        *time.Time
}
type Store interface {
	CreateUserWithSession(context.Context, User, Session) (User, error)
	UserByEmail(context.Context, string) (User, error)
	UserByID(context.Context, string) (User, error)
	CreateSessionWithAudit(context.Context, Session, string, string) error
	SessionByTokenHash(context.Context, string) (Session, error)
	RevokeSessionWithAudit(context.Context, string, string) error
}
type PhoneLoginStore interface {
	UserByPhone(context.Context, string) (User, error)
}
type ProfileStore interface {
	UpdateDisplayNameWithAudit(context.Context, string, string) (User, error)
}
type AlternateNumberStore interface {
	SetAlternateNumberWithAudit(context.Context, string, string) (User, error)
}
type PasswordStore interface {
	ChangePasswordAndRevokeSessions(context.Context, string, string, string) error
}
type RefreshStore interface {
	SessionByRefreshTokenHash(context.Context, string) (Session, error)
	RotateSessionWithAudit(context.Context, string, Session, string) error
	RevokeSessionFamilyWithAudit(context.Context, string, string) error
}
type Clock interface{ Now() time.Time }
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }

type Result struct {
	User             User      `json:"user"`
	Token            string    `json:"access_token"`
	TokenType        string    `json:"token_type"`
	ExpiresAt        time.Time `json:"expires_at"`
	RefreshToken     string    `json:"refresh_token"`
	RefreshExpiresAt time.Time `json:"refresh_expires_at"`
}
type Service struct {
	store Store
	clock Clock
}

func NewService(store Store, clock Clock) *Service {
	if clock == nil {
		clock = systemClock{}
	}
	return &Service{store: store, clock: clock}
}

func (s *Service) Register(ctx context.Context, email, password string) (Result, error) {
	return s.RegisterWithName(ctx, email, password, "")
}

func (s *Service) RegisterWithName(ctx context.Context, email, password, displayName string) (Result, error) {
	if s == nil || s.store == nil {
		return Result{}, errors.New("authentication service is not configured")
	}
	email, err := normalizeEmail(email)
	if err != nil || len(password) < 12 || len(password) > 128 {
		return Result{}, ErrInvalidInput
	}
	if displayName != "" {
		displayName, err = normalizeDisplayName(displayName)
		if err != nil {
			return Result{}, ErrInvalidInput
		}
	}
	hash, err := HashPassword(password)
	if err != nil {
		return Result{}, fmt.Errorf("hash password: %w", err)
	}
	id, err := randomToken(18)
	if err != nil {
		return Result{}, err
	}
	token, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	refreshToken, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	familyToken, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	now := s.clock.Now()
	expires := now.Add(sessionTTL)
	refreshExpires := now.Add(refreshSessionTTL)
	user := User{ID: id, DisplayName: displayName, Email: email, Role: "customer", Status: "active", PasswordHash: hash, CreatedAt: s.clock.Now()}
	session := Session{TokenHash: hashToken(token), RefreshTokenHash: hashToken(refreshToken), FamilyID: hashToken(familyToken), UserID: id, ExpiresAt: expires, RefreshExpiresAt: refreshExpires}
	user, err = s.store.CreateUserWithSession(ctx, user, session)
	if err != nil {
		return Result{}, err
	}
	user.PasswordHash = ""
	return Result{User: user, Token: token, TokenType: "Bearer", ExpiresAt: expires, RefreshToken: refreshToken, RefreshExpiresAt: refreshExpires}, nil
}
func (s *Service) RegisterWithPhone(ctx context.Context, rawPhone, password, displayName string) (Result, error) {
	if s == nil || s.store == nil || len(password) < 12 || len(password) > 128 {
		return Result{}, ErrInvalidInput
	}
	identifier, err := recipients.NormalizeIdentifier(rawPhone)
	if err != nil || identifier.Type != recipients.IdentifierMobile {
		return Result{}, ErrInvalidInput
	}
	if displayName != "" {
		displayName, err = normalizeDisplayName(displayName)
		if err != nil {
			return Result{}, ErrInvalidInput
		}
	}
	hash, err := HashPassword(password)
	if err != nil {
		return Result{}, err
	}
	id, err := randomToken(18)
	if err != nil {
		return Result{}, err
	}
	token, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	refresh, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	family, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	now := s.clock.Now()
	expires := now.Add(sessionTTL)
	refreshExpires := now.Add(refreshSessionTTL)
	user := User{ID: id, PhoneE164: identifier.Value, DisplayName: displayName, Role: "customer", Status: "active", PasswordHash: hash, CreatedAt: now}
	session := Session{TokenHash: hashToken(token), RefreshTokenHash: hashToken(refresh), FamilyID: hashToken(family), UserID: id, ExpiresAt: expires, RefreshExpiresAt: refreshExpires}
	creator, ok := s.store.(interface {
		CreatePhoneUserWithSession(context.Context, User, Session) (User, error)
	})
	if !ok {
		return Result{}, errors.New("phone registration is not configured")
	}
	user, err = creator.CreatePhoneUserWithSession(ctx, user, session)
	if err != nil {
		return Result{}, err
	}
	user.PasswordHash = ""
	return Result{User: user, Token: token, TokenType: "Bearer", ExpiresAt: expires, RefreshToken: refresh, RefreshExpiresAt: refreshExpires}, nil
}

func (s *Service) LoginWithPhoneAndPassword(ctx context.Context, rawPhone, password string) (Result, error) {
	if s == nil || s.store == nil || len(password) == 0 || len(password) > 128 {
		return Result{}, ErrInvalidCredentials
	}
	identifier, err := recipients.NormalizeIdentifier(rawPhone)
	if err != nil || identifier.Type != recipients.IdentifierMobile {
		return Result{}, ErrInvalidCredentials
	}
	store, ok := s.store.(PhoneLoginStore)
	if !ok {
		return Result{}, ErrInvalidCredentials
	}
	user, err := store.UserByPhone(ctx, identifier.Value)
	if err != nil || user.Status != "active" || user.Role != "customer" || user.PhoneVerifiedAt == nil {
		_ = argon2.IDKey([]byte(password), []byte("momken-wallet-dummy-salt"), argonIterations, argonMemory, argonParallelism, argonKeyLength)
		return Result{}, ErrInvalidCredentials
	}
	valid, err := VerifyPassword(user.PasswordHash, password)
	if err != nil || !valid {
		return Result{}, ErrInvalidCredentials
	}
	token, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	refresh, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	family, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	now := s.clock.Now()
	expires := now.Add(sessionTTL)
	refreshExpires := now.Add(refreshSessionTTL)
	session := Session{TokenHash: hashToken(token), RefreshTokenHash: hashToken(refresh), FamilyID: hashToken(family), UserID: user.ID, ExpiresAt: expires, RefreshExpiresAt: refreshExpires}
	if err := s.store.CreateSessionWithAudit(ctx, session, "auth.phone_password.login", user.ID); err != nil {
		return Result{}, err
	}
	user.PasswordHash = ""
	return Result{User: user, Token: token, TokenType: "Bearer", ExpiresAt: expires, RefreshToken: refresh, RefreshExpiresAt: refreshExpires}, nil
}

func (s *Service) Login(ctx context.Context, email, password string) (Result, error) {
	if s == nil || s.store == nil {
		return Result{}, errors.New("authentication service is not configured")
	}
	email, err := normalizeEmail(email)
	if err != nil || len(password) == 0 || len(password) > 128 {
		return Result{}, ErrInvalidCredentials
	}
	user, err := s.store.UserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, ErrInvalidCredentials) {
			_ = argon2.IDKey([]byte(password), []byte("momken-wallet-dummy-salt"), argonIterations, argonMemory, argonParallelism, argonKeyLength)
			return Result{}, ErrInvalidCredentials
		}
		return Result{}, fmt.Errorf("load account for authentication: %w", err)
	}
	if user.Status != "active" {
		return Result{}, ErrInvalidCredentials
	}
	valid, err := VerifyPassword(user.PasswordHash, password)
	if err != nil || !valid {
		return Result{}, ErrInvalidCredentials
	}
	token, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	refreshToken, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	familyToken, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	now := s.clock.Now()
	expires := now.Add(sessionTTL)
	refreshExpires := now.Add(refreshSessionTTL)
	session := Session{TokenHash: hashToken(token), RefreshTokenHash: hashToken(refreshToken), FamilyID: hashToken(familyToken), UserID: user.ID, ExpiresAt: expires, RefreshExpiresAt: refreshExpires}
	if err := s.store.CreateSessionWithAudit(ctx, session, "auth.login", user.ID); err != nil {
		return Result{}, fmt.Errorf("persist login session: %w", err)
	}
	user.PasswordHash = ""
	return Result{User: user, Token: token, TokenType: "Bearer", ExpiresAt: expires, RefreshToken: refreshToken, RefreshExpiresAt: refreshExpires}, nil
}
func (s *Service) VerifiedPhoneUser(ctx context.Context, phone string) (User, error) {
	if s == nil || s.store == nil || len(phone) != 13 || !strings.HasPrefix(phone, "+9677") {
		return User{}, ErrInvalidCredentials
	}
	for _, r := range phone[5:] {
		if r < '0' || r > '9' {
			return User{}, ErrInvalidCredentials
		}
	}
	store, ok := s.store.(PhoneLoginStore)
	if !ok {
		return User{}, ErrInvalidCredentials
	}
	user, err := store.UserByPhone(ctx, phone)
	if err != nil || user.Status != "active" || user.Role != "customer" || user.PhoneVerifiedAt == nil || user.PhoneE164 != phone {
		return User{}, ErrInvalidCredentials
	}
	return user, nil
}

func (s *Service) LoginWithVerifiedPhone(ctx context.Context, phone string) (Result, error) {
	if s == nil || s.store == nil || len(phone) != 13 || !strings.HasPrefix(phone, "+9677") {
		return Result{}, ErrInvalidCredentials
	}
	for _, r := range phone[5:] {
		if r < '0' || r > '9' {
			return Result{}, ErrInvalidCredentials
		}
	}
	store, ok := s.store.(PhoneLoginStore)
	if !ok {
		return Result{}, ErrInvalidCredentials
	}
	user, err := store.UserByPhone(ctx, phone)
	if err != nil {
		return Result{}, ErrInvalidCredentials
	}
	if user.Status != "active" || user.Role != "customer" || user.PhoneVerifiedAt == nil || user.PhoneE164 != phone {
		return Result{}, ErrInvalidCredentials
	}
	token, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	expires := s.clock.Now().Add(phoneOTPSessionTTL)
	session := Session{TokenHash: hashToken(token), UserID: user.ID, ExpiresAt: expires}
	if err := s.store.CreateSessionWithAudit(ctx, session, "auth.phone_otp.login", user.ID); err != nil {
		return Result{}, fmt.Errorf("persist phone OTP login session: %w", err)
	}
	user.PasswordHash = ""
	return Result{User: user, Token: token, TokenType: "Bearer", ExpiresAt: expires}, nil
}

func (s *Service) Refresh(ctx context.Context, refreshToken string) (Result, error) {
	if s == nil || s.store == nil || refreshToken == "" || len(refreshToken) > 256 {
		return Result{}, ErrUnauthenticated
	}
	refreshStore, ok := s.store.(RefreshStore)
	if !ok {
		return Result{}, ErrUnauthenticated
	}
	oldHash := hashToken(refreshToken)
	oldSession, err := refreshStore.SessionByRefreshTokenHash(ctx, oldHash)
	if errors.Is(err, ErrUnauthenticated) {
		return Result{}, ErrUnauthenticated
	}
	if err != nil {
		return Result{}, fmt.Errorf("load refresh session: %w", err)
	}
	if oldSession.RefreshExpiresAt.IsZero() || !s.clock.Now().Before(oldSession.RefreshExpiresAt) || oldSession.FamilyID == "" {
		return Result{}, ErrUnauthenticated
	}
	if oldSession.RevokedAt != nil {
		if err := refreshStore.RevokeSessionFamilyWithAudit(ctx, oldSession.FamilyID, oldSession.UserID); err != nil {
			return Result{}, fmt.Errorf("revoke reused refresh-token family: %w", err)
		}
		return Result{}, ErrUnauthenticated
	}
	user, err := s.store.UserByID(ctx, oldSession.UserID)
	if errors.Is(err, ErrInvalidCredentials) || (err == nil && user.Status != "active") {
		return Result{}, ErrUnauthenticated
	}
	if err != nil {
		return Result{}, fmt.Errorf("load refresh account: %w", err)
	}
	accessToken, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	newRefreshToken, err := randomToken(32)
	if err != nil {
		return Result{}, err
	}
	now := s.clock.Now()
	accessExpires := now.Add(sessionTTL)
	refreshExpires := now.Add(refreshSessionTTL)
	next := Session{TokenHash: hashToken(accessToken), RefreshTokenHash: hashToken(newRefreshToken), FamilyID: oldSession.FamilyID, UserID: user.ID, ExpiresAt: accessExpires, RefreshExpiresAt: refreshExpires}
	if err := refreshStore.RotateSessionWithAudit(ctx, oldHash, next, user.ID); err != nil {
		if errors.Is(err, ErrUnauthenticated) {
			if revokeErr := refreshStore.RevokeSessionFamilyWithAudit(ctx, oldSession.FamilyID, user.ID); revokeErr != nil {
				return Result{}, fmt.Errorf("revoke refresh-token family after rotation conflict: %w", revokeErr)
			}
			return Result{}, ErrUnauthenticated
		}
		return Result{}, fmt.Errorf("rotate refresh session: %w", err)
	}
	user.PasswordHash = ""
	return Result{User: user, Token: accessToken, TokenType: "Bearer", ExpiresAt: accessExpires, RefreshToken: newRefreshToken, RefreshExpiresAt: refreshExpires}, nil
}

func (s *Service) UpdateDisplayName(ctx context.Context, token, displayName string) (User, error) {
	if s == nil || s.store == nil || token == "" || len(token) > 256 {
		return User{}, ErrUnauthenticated
	}
	name, err := normalizeDisplayName(displayName)
	if err != nil {
		return User{}, ErrInvalidInput
	}
	session, err := s.store.SessionByTokenHash(ctx, hashToken(token))
	if err != nil || !s.clock.Now().Before(session.ExpiresAt) {
		return User{}, ErrUnauthenticated
	}
	user, err := s.store.UserByID(ctx, session.UserID)
	if err != nil || user.Status != "active" {
		return User{}, ErrUnauthenticated
	}
	if user.Role != "customer" {
		return User{}, ErrInvalidInput
	}
	store, ok := s.store.(ProfileStore)
	if !ok {
		return User{}, errors.New("profile management is not configured")
	}
	updated, err := store.UpdateDisplayNameWithAudit(ctx, user.ID, name)
	if err != nil {
		return User{}, fmt.Errorf("update customer display name: %w", err)
	}
	updated.PasswordHash = ""
	return updated, nil
}

func normalizeDisplayName(value string) (string, error) {
	for _, r := range value {
		if unicode.IsControl(r) {
			return "", ErrInvalidInput
		}
	}
	value = strings.Join(strings.Fields(strings.TrimSpace(value)), " ")
	count := utf8.RuneCountInString(value)
	if count < 2 || count > 80 {
		return "", ErrInvalidInput
	}
	for _, r := range value {
		if unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsSpace(r) || r == '-' || r == 39 || r == '’' || r == '.' {
			continue
		}
		return "", ErrInvalidInput
	}
	return value, nil
}

func (s *Service) SetAlternateNumber(ctx context.Context, token, alternateNumber string) (User, error) {
	if s == nil || s.store == nil {
		return User{}, errors.New("authentication service is not configured")
	}
	user, err := s.Authenticate(ctx, token)
	if err != nil {
		return User{}, err
	}
	alternateNumber, err = normalizeAlternateNumber(alternateNumber)
	if err != nil {
		return User{}, ErrInvalidInput
	}
	store, ok := s.store.(AlternateNumberStore)
	if !ok {
		return User{}, errors.New("alternate number service is not configured")
	}
	return store.SetAlternateNumberWithAudit(ctx, user.ID, alternateNumber)
}

func normalizeAlternateNumber(value string) (string, error) {
	var normalized strings.Builder
	for _, digit := range strings.TrimSpace(value) {
		switch {
		case digit >= '0' && digit <= '9':
			normalized.WriteRune(digit)
		case digit >= '\u0660' && digit <= '\u0669':
			normalized.WriteRune('0' + digit - '\u0660')
		case digit >= '\u06f0' && digit <= '\u06f9':
			normalized.WriteRune('0' + digit - '\u06f0')
		default:
			return "", ErrInvalidInput
		}
	}
	if normalized.Len() != 10 {
		return "", ErrInvalidInput
	}
	return normalized.String(), nil
}

func (s *Service) ChangePassword(ctx context.Context, token, currentPassword, newPassword string) error {
	if s == nil || s.store == nil || token == "" || len(token) > 256 {
		return ErrUnauthenticated
	}
	if len(currentPassword) == 0 || len(currentPassword) > 128 || len(newPassword) < 12 || len(newPassword) > 128 {
		return ErrInvalidInput
	}
	session, err := s.store.SessionByTokenHash(ctx, hashToken(token))
	if err != nil || !s.clock.Now().Before(session.ExpiresAt) {
		return ErrUnauthenticated
	}
	user, err := s.store.UserByID(ctx, session.UserID)
	if errors.Is(err, ErrInvalidCredentials) || (err == nil && user.Status != "active") {
		return ErrUnauthenticated
	}
	if err != nil {
		return fmt.Errorf("load account for password change: %w", err)
	}
	valid, err := VerifyPassword(user.PasswordHash, currentPassword)
	if err != nil || !valid {
		return ErrInvalidCredentials
	}
	same, err := VerifyPassword(user.PasswordHash, newPassword)
	if err != nil {
		return fmt.Errorf("verify new password reuse: %w", err)
	}
	if same {
		return ErrInvalidInput
	}
	newHash, err := HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("hash new password: %w", err)
	}
	store, ok := s.store.(PasswordStore)
	if !ok {
		return errors.New("password management is not configured")
	}
	if err := store.ChangePasswordAndRevokeSessions(ctx, user.ID, user.PasswordHash, newHash); err != nil {
		return fmt.Errorf("change password: %w", err)
	}
	return nil
}

func (s *Service) Authenticate(ctx context.Context, token string) (User, error) {
	if s == nil || s.store == nil || token == "" || len(token) > 256 {
		return User{}, ErrUnauthenticated
	}
	session, err := s.store.SessionByTokenHash(ctx, hashToken(token))
	if err != nil || !s.clock.Now().Before(session.ExpiresAt) {
		return User{}, ErrUnauthenticated
	}
	user, err := s.store.UserByID(ctx, session.UserID)
	if err != nil || user.Status != "active" {
		return User{}, ErrUnauthenticated
	}
	user.PasswordHash = ""
	return user, nil
}
func (s *Service) Logout(ctx context.Context, token string) error {
	if s == nil || s.store == nil || token == "" || len(token) > 256 {
		return ErrUnauthenticated
	}
	hash := hashToken(token)
	session, err := s.store.SessionByTokenHash(ctx, hash)
	if err != nil {
		return ErrUnauthenticated
	}
	return s.store.RevokeSessionWithAudit(ctx, hash, session.UserID)
}
func normalizeEmail(value string) (string, error) {
	value = strings.TrimSpace(strings.ToLower(value))
	parsed, err := mail.ParseAddress(value)
	if err != nil || parsed.Address != value || len(value) > 254 {
		return "", ErrInvalidInput
	}
	return value, nil
}
func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
func HashPassword(password string) (string, error) {
	if len(password) < 12 || len(password) > 128 {
		return "", ErrInvalidInput
	}
	salt := make([]byte, argonSaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonIterations, argonMemory, argonParallelism, argonKeyLength)
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", argonMemory, argonIterations, argonParallelism, base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key)), nil
}
func VerifyPassword(encoded, password string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != "v=19" {
		return false, errors.New("invalid password hash format")
	}
	var memory, iterations, parallelism uint64
	for _, field := range strings.Split(parts[3], ",") {
		kv := strings.SplitN(field, "=", 2)
		if len(kv) != 2 {
			return false, errors.New("invalid argon2 parameters")
		}
		value, err := strconv.ParseUint(kv[1], 10, 32)
		if err != nil {
			return false, err
		}
		switch kv[0] {
		case "m":
			memory = value
		case "t":
			iterations = value
		case "p":
			parallelism = value
		default:
			return false, errors.New("unknown argon2 parameter")
		}
	}
	if memory < 8*1024 || memory > 128*1024 || iterations < 1 || iterations > 6 || parallelism < 1 || parallelism > 4 {
		return false, errors.New("argon2 parameters outside accepted bounds")
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return false, errors.New("invalid password salt")
	}
	expected, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(expected) < 16 || len(expected) > 64 {
		return false, errors.New("invalid password digest")
	}
	actual := argon2.IDKey([]byte(password), salt, uint32(iterations), uint32(memory), uint8(parallelism), uint32(len(expected)))
	return subtle.ConstantTimeCompare(actual, expected) == 1, nil
}
