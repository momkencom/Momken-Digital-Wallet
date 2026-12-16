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
	"net"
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
	ErrInvalidCredentials        = errors.New("invalid phone or password")
	ErrUnauthenticated           = errors.New("authentication required")
	ErrInvalidInput              = errors.New("invalid authentication input")
	ErrAlternateNumberTaken      = errors.New("alternate number is already in use")
	ErrAlternateNumberAlreadySet = errors.New("alternate number cannot be changed")
	ErrMFAUnavailable            = errors.New("phone second factor is unavailable")
	ErrMFARateLimited            = errors.New("phone second factor rate limited")
	ErrInvalidMFAChallenge       = errors.New("invalid or expired phone MFA challenge")
)

const (
	sessionTTL        = 15 * time.Minute
	refreshSessionTTL = 30 * 24 * time.Hour
	argonMemory       = 19 * 1024
	argonIterations   = 2
	argonParallelism  = 1
	argonSaltLength   = 16
	argonKeyLength    = 32
)

type User struct {
	ID              string     `json:"id"`
	FirstName       string     `json:"first_name,omitempty"`
	SecondName      string     `json:"second_name,omitempty"`
	ThirdName       string     `json:"third_name,omitempty"`
	LastName        string     `json:"last_name,omitempty"`
	Gender          string     `json:"gender,omitempty"`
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
	CreatedAt        time.Time
	UserAgent        string
	IPAddress        string
}
type Store interface {
	CreateUserWithSession(context.Context, User, Session) (User, error)
	UserByID(context.Context, string) (User, error)
	CreateSessionWithAudit(context.Context, Session, string, string) error
	SessionByTokenHash(context.Context, string) (Session, error)
	RevokeSessionWithAudit(context.Context, string, string) error
}
type PhoneLoginStore interface {
	UserByPhone(context.Context, string) (User, error)
}
type PreAuthPhoneStore interface {
	ResolvePreAuthPhone(context.Context, string) (User, bool, error)
}
type ProvisionalPhoneOnboardingStore interface {
	CreateProvisionalPhoneUser(context.Context, User, string, string, time.Time, time.Time) (User, error)
	RefreshProvisionalPhoneContinuation(context.Context, string, string, string, string, time.Time, time.Time) error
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
type SessionManagementStore interface {
	ActiveSessionsByUser(context.Context, string) ([]Session, error)
	RevokeOwnedSession(context.Context, string, string) error
}
type NewDeviceNotifier interface {
	NotifyNewDevice(context.Context, User, SessionMetadata, string) error
}
type sessionMetadataContextKey struct{}
type SessionMetadata struct {
	UserAgent string
	IPAddress string
}

func WithSessionMetadata(ctx context.Context, userAgent, remoteAddr string) context.Context {
	if len(userAgent) > 512 {
		userAgent = userAgent[:512]
	}
	ip := ""
	if host, _, err := net.SplitHostPort(remoteAddr); err == nil {
		ip = host
	} else if net.ParseIP(remoteAddr) != nil {
		ip = remoteAddr
	}
	if len(ip) > 64 {
		ip = ""
	}
	return context.WithValue(ctx, sessionMetadataContextKey{}, SessionMetadata{UserAgent: userAgent, IPAddress: ip})
}

func withSessionMetadata(ctx context.Context, session *Session) {
	if v, ok := ctx.Value(sessionMetadataContextKey{}).(SessionMetadata); ok {
		session.UserAgent = v.UserAgent
		session.IPAddress = v.IPAddress
	}
}

type SessionInfo struct {
	ID        string    `json:"session_id"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
	Current   bool      `json:"current"`
	UserAgent string    `json:"user_agent,omitempty"`
	IPAddress string    `json:"ip_address,omitempty"`
}
type SessionRevocationStore interface {
	RevokeAllSessionsWithAudit(context.Context, string) error
}
type OtherSessionRevocationStore interface {
	RevokeOtherSessionsWithAudit(context.Context, string, string) (int64, error)
}
type KnownDeviceStore interface {
	HasKnownDevice(context.Context, string, string) (bool, error)
}
type PhoneLoginChallenge struct {
	ChallengeID    string
	DeliveryStatus string
	ExpiresAt      time.Time
	ResendAfter    time.Time
}
type PhoneLoginChallengeIssuer interface {
	RequestLogin(context.Context, string, string) (PhoneLoginChallenge, error)
	VerifyLogin(context.Context, string, string, string, string) error
}
type PasswordRecoveryChallengeIssuer interface {
	RequestPasswordRecovery(context.Context, string, string) (PhoneLoginChallenge, error)
	VerifyPasswordRecovery(context.Context, string, string, string, string) error
}
type PasswordResetStore interface {
	ResetPasswordAndRevokeSessions(context.Context, string, string, string) error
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
	User                  User      `json:"user,omitempty"`
	Token                 string    `json:"access_token,omitempty"`
	TokenType             string    `json:"token_type,omitempty"`
	ExpiresAt             time.Time `json:"expires_at,omitempty"`
	RefreshToken          string    `json:"refresh_token,omitempty"`
	RefreshExpiresAt      time.Time `json:"refresh_expires_at,omitempty"`
	MFARequired           bool      `json:"mfa_required,omitempty"`
	MFAEnrollmentRequired bool      `json:"mfa_enrollment_required,omitempty"`
	ChallengeID           string    `json:"challenge_id,omitempty"`
	DeliveryStatus        string    `json:"delivery_status,omitempty"`
	OTPExpiresAt          time.Time `json:"otp_expires_at,omitempty"`
	ResendAfter           time.Time `json:"resend_after,omitempty"`
	NewDevice             bool      `json:"new_device_login,omitempty"`
	OnboardingRequired    bool      `json:"onboarding_required,omitempty"`
	OnboardingToken       string    `json:"onboarding_token,omitempty"`
	OnboardingExpiresAt   time.Time `json:"onboarding_expires_at,omitempty"`
}
type Service struct {
	store                  Store
	clock                  Clock
	phoneLoginIssuer       PhoneLoginChallengeIssuer
	passwordRecoveryIssuer PasswordRecoveryChallengeIssuer
	newDeviceNotifier      NewDeviceNotifier
}

func NewService(store Store, clock Clock) *Service {
	if clock == nil {
		clock = systemClock{}
	}
	return &Service{store: store, clock: clock}
}

func (s *Service) RevokeOtherSessions(ctx context.Context, token string) (int64, error) {
	if s == nil || s.store == nil || token == "" || len(token) > 256 {
		return 0, ErrUnauthenticated
	}
	currentHash := hashToken(token)
	current, err := s.store.SessionByTokenHash(ctx, currentHash)
	if err != nil || !s.clock.Now().Before(current.ExpiresAt) {
		return 0, ErrUnauthenticated
	}
	store, ok := s.store.(OtherSessionRevocationStore)
	if !ok {
		return 0, errors.New("session revocation is not configured")
	}
	return store.RevokeOtherSessionsWithAudit(ctx, current.UserID, currentHash)
}
func (s *Service) SetPhoneLoginChallengeIssuer(issuer PhoneLoginChallengeIssuer) {
	if s != nil {
		s.phoneLoginIssuer = issuer
	}
}
func (s *Service) SetNewDeviceNotifier(notifier NewDeviceNotifier) {
	if s != nil {
		s.newDeviceNotifier = notifier
	}
}
func (s *Service) SetPasswordRecoveryChallengeIssuer(issuer PasswordRecoveryChallengeIssuer) {
	if s != nil {
		s.passwordRecoveryIssuer = issuer
	}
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
		displayName, err = normalizeDisplayNameLimit(displayName, 320)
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
	withSessionMetadata(ctx, &session)
	user, err = s.store.CreateUserWithSession(ctx, user, session)
	if err != nil {
		return Result{}, err
	}
	user.PasswordHash = ""
	return Result{User: user, Token: token, TokenType: "Bearer", ExpiresAt: expires, RefreshToken: refreshToken, RefreshExpiresAt: refreshExpires}, nil
}
func (s *Service) RegisterWithPhone(ctx context.Context, rawPhone, password, displayName string) (Result, error) {
	return s.registerWithPhoneProfile(ctx, rawPhone, password, displayName, "", "", "", "", "")
}

func (s *Service) RegisterIndividualWithProfile(ctx context.Context, rawPhone, password, firstName, secondName, thirdName, lastName, gender string) (Result, error) {
	parts := []*string{&firstName, &secondName, &thirdName, &lastName}
	for i, part := range parts {
		*part = strings.TrimSpace(*part)
		if (i == 0 || i == 3) && *part == "" {
			return Result{}, ErrInvalidInput
		}
		if utf8.RuneCountInString(*part) > 80 {
			return Result{}, ErrInvalidInput
		}
		for _, r := range *part {
			if unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsSpace(r) || r == '-' || r == 39 || r == '’' || r == '.' {
				continue
			}
			return Result{}, ErrInvalidInput
		}
	}
	gender = strings.ToLower(strings.TrimSpace(gender))
	if gender != "male" && gender != "female" {
		return Result{}, ErrInvalidInput
	}
	nameParts := make([]string, 0, 4)
	for _, part := range parts {
		if *part != "" {
			nameParts = append(nameParts, *part)
		}
	}
	return s.registerWithPhoneProfile(ctx, rawPhone, password, strings.Join(nameParts, " "), firstName, secondName, thirdName, lastName, gender)
}

func (s *Service) registerWithPhoneProfile(ctx context.Context, rawPhone, password, displayName, firstName, secondName, thirdName, lastName, gender string) (Result, error) {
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
	user := User{ID: id, PhoneE164: identifier.Value, DisplayName: displayName, FirstName: firstName, SecondName: secondName, ThirdName: thirdName, LastName: lastName, Gender: gender, Role: "customer", Status: "pending_verification", PasswordHash: hash, CreatedAt: now}
	session := Session{TokenHash: hashToken(token), RefreshTokenHash: hashToken(refresh), FamilyID: hashToken(family), UserID: id, ExpiresAt: expires, RefreshExpiresAt: refreshExpires}
	withSessionMetadata(ctx, &session)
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
	if err != nil || (!isStaffRole(user.Role) && user.Role != "customer") ||
		(user.Status != "active" && user.Status != "pending_verification") ||
		(user.Status == "active" && user.PhoneVerifiedAt == nil) {
		_ = argon2.IDKey([]byte(password), []byte("momken-wallet-dummy-salt"), argonIterations, argonMemory, argonParallelism, argonKeyLength)
		return Result{}, ErrInvalidCredentials
	}
	valid, err := VerifyPassword(user.PasswordHash, password)
	if err != nil || !valid {
		return Result{}, ErrInvalidCredentials
	}
	if user.Status == "pending_verification" {
		token, err := randomToken(32)
		if err != nil {
			return Result{}, err
		}
		expires := s.clock.Now().Add(5 * time.Minute)
		session := Session{TokenHash: hashToken(token), UserID: user.ID, ExpiresAt: expires}
		withSessionMetadata(ctx, &session)
		if err := s.store.CreateSessionWithAudit(ctx, session, "auth.staff.phone_enrollment_started", user.ID); err != nil {
			return Result{}, fmt.Errorf("persist restricted staff phone enrollment session: %w", err)
		}
		user.PasswordHash = ""
		return Result{User: user, Token: token, TokenType: "Bearer", ExpiresAt: expires, MFAEnrollmentRequired: true}, nil
	}
	if s.phoneLoginIssuer == nil {
		return Result{}, ErrMFAUnavailable
	}
	challenge, err := s.phoneLoginIssuer.RequestLogin(ctx, user.ID, identifier.Value)
	if err != nil {
		return Result{}, err
	}
	if challenge.ChallengeID == "" || !s.clock.Now().Before(challenge.ExpiresAt) || (challenge.DeliveryStatus != "accepted") {
		return Result{}, ErrMFAUnavailable
	}
	return Result{MFARequired: true, ChallengeID: challenge.ChallengeID, DeliveryStatus: challenge.DeliveryStatus, OTPExpiresAt: challenge.ExpiresAt, ResendAfter: challenge.ResendAfter}, nil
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

func (s *Service) CompletePhoneLogin(ctx context.Context, challengeID, rawPhone, code string) (Result, error) {
	if s == nil || s.store == nil {
		return Result{}, ErrUnauthenticated
	}
	if s.phoneLoginIssuer == nil {
		return Result{}, ErrMFAUnavailable
	}
	if strings.TrimSpace(challengeID) == "" {
		return Result{}, ErrInvalidMFAChallenge
	}
	identifier, err := recipients.NormalizeIdentifier(rawPhone)
	if err != nil || identifier.Type != recipients.IdentifierMobile {
		return Result{}, ErrInvalidCredentials
	}
	phoneStore, ok := s.store.(PhoneLoginStore)
	if !ok {
		return Result{}, ErrInvalidCredentials
	}
	user, err := phoneStore.UserByPhone(ctx, identifier.Value)
	if err != nil || user.Status != "active" || (!isStaffRole(user.Role) && user.Role != "customer") || user.PhoneVerifiedAt == nil || user.PhoneE164 != identifier.Value {
		return Result{}, ErrInvalidCredentials
	}
	if err := s.phoneLoginIssuer.VerifyLogin(ctx, challengeID, user.ID, identifier.Value, code); err != nil {
		if errors.Is(err, ErrInvalidMFAChallenge) {
			return Result{}, ErrInvalidMFAChallenge
		}
		return Result{}, err
	}
	newDevice := false
	if metadata, ok := ctx.Value(sessionMetadataContextKey{}).(SessionMetadata); ok && metadata.UserAgent != "" {
		if deviceStore, supported := s.store.(KnownDeviceStore); supported {
			known, lookupErr := deviceStore.HasKnownDevice(ctx, user.ID, metadata.UserAgent)
			if lookupErr != nil {
				return Result{}, fmt.Errorf("check known login device: %w", lookupErr)
			}
			newDevice = !known
		}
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
	withSessionMetadata(ctx, &session)
	action := "auth.phone_mfa.login"
	if newDevice {
		action = "auth.new_device.login"
	}
	if err := s.store.CreateSessionWithAudit(ctx, session, action, user.ID); err != nil {
		return Result{}, fmt.Errorf("persist phone MFA login session: %w", err)
	}
	if newDevice && s.newDeviceNotifier != nil {
		metadata, _ := ctx.Value(sessionMetadataContextKey{}).(SessionMetadata)
		notifyCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		_ = s.newDeviceNotifier.NotifyNewDevice(notifyCtx, user, metadata, session.TokenHash)
		cancel()
	}
	user.PasswordHash = ""
	return Result{User: user, Token: token, TokenType: "Bearer", ExpiresAt: expires, RefreshToken: refresh, RefreshExpiresAt: refreshExpires, NewDevice: newDevice}, nil
}

func (s *Service) RequestPasswordRecovery(ctx context.Context, rawPhone string) (PhoneLoginChallenge, error) {
	if s == nil || s.store == nil {
		return PhoneLoginChallenge{}, errors.New("authentication service is not configured")
	}
	identifier, err := recipients.NormalizeIdentifier(rawPhone)
	if err != nil || identifier.Type != recipients.IdentifierMobile {
		return PhoneLoginChallenge{}, ErrInvalidInput
	}
	store, ok := s.store.(PhoneLoginStore)
	if !ok {
		return PhoneLoginChallenge{}, nil
	}
	user, err := store.UserByPhone(ctx, identifier.Value)
	if errors.Is(err, ErrInvalidCredentials) {
		return PhoneLoginChallenge{}, nil
	}
	if err != nil {
		return PhoneLoginChallenge{}, fmt.Errorf("load account for password recovery: %w", err)
	}
	if user.Status != "active" || user.PhoneVerifiedAt == nil || user.PhoneE164 != identifier.Value {
		return PhoneLoginChallenge{}, nil
	}
	if s.passwordRecoveryIssuer == nil {
		return PhoneLoginChallenge{}, ErrMFAUnavailable
	}
	challenge, err := s.passwordRecoveryIssuer.RequestPasswordRecovery(ctx, user.ID, identifier.Value)
	if err != nil {
		return PhoneLoginChallenge{}, err
	}
	if challenge.ChallengeID == "" || !s.clock.Now().Before(challenge.ExpiresAt) || (challenge.DeliveryStatus != "accepted") {
		return PhoneLoginChallenge{}, ErrMFAUnavailable
	}
	return challenge, nil
}

func (s *Service) CompletePasswordRecovery(ctx context.Context, challengeID, rawPhone, code, newPassword string) error {
	if s == nil || s.store == nil || strings.TrimSpace(challengeID) == "" {
		return ErrInvalidMFAChallenge
	}
	if len(newPassword) < 12 || len(newPassword) > 128 {
		return ErrInvalidInput
	}
	identifier, err := recipients.NormalizeIdentifier(rawPhone)
	if err != nil || identifier.Type != recipients.IdentifierMobile {
		return ErrInvalidMFAChallenge
	}
	phoneStore, ok := s.store.(PhoneLoginStore)
	if !ok {
		return ErrInvalidMFAChallenge
	}
	user, err := phoneStore.UserByPhone(ctx, identifier.Value)
	if errors.Is(err, ErrInvalidCredentials) {
		return ErrInvalidMFAChallenge
	}
	if err != nil {
		return fmt.Errorf("load account for password recovery completion: %w", err)
	}
	if user.Status != "active" || user.PhoneVerifiedAt == nil || user.PhoneE164 != identifier.Value {
		return ErrInvalidMFAChallenge
	}
	same, verifyErr := VerifyPassword(user.PasswordHash, newPassword)
	if verifyErr != nil {
		return fmt.Errorf("verify recovered password reuse: %w", verifyErr)
	}
	if same {
		return ErrInvalidInput
	}
	if s.passwordRecoveryIssuer == nil {
		return ErrMFAUnavailable
	}
	if err := s.passwordRecoveryIssuer.VerifyPasswordRecovery(ctx, challengeID, user.ID, identifier.Value, code); err != nil {
		if errors.Is(err, ErrInvalidMFAChallenge) {
			return ErrInvalidMFAChallenge
		}
		return err
	}
	newHash, err := HashPassword(newPassword)
	if err != nil {
		return fmt.Errorf("hash recovered password: %w", err)
	}
	store, ok := s.store.(PasswordResetStore)
	if !ok {
		return errors.New("password recovery is not configured")
	}
	if err := store.ResetPasswordAndRevokeSessions(ctx, user.ID, identifier.Value, newHash); err != nil {
		return fmt.Errorf("persist recovered password: %w", err)
	}
	return nil
}

func isStaffRole(role string) bool {
	switch role {
	case "merchant", "agent", "operations", "admin":
		return true
	default:
		return false
	}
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
	withSessionMetadata(ctx, &next)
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
	return normalizeDisplayNameLimit(value, 80)
}

func normalizeDisplayNameLimit(value string, maxRunes int) (string, error) {
	for _, r := range value {
		if unicode.IsControl(r) {
			return "", ErrInvalidInput
		}
	}
	value = strings.Join(strings.Fields(strings.TrimSpace(value)), " ")
	count := utf8.RuneCountInString(value)
	if count < 2 || count > maxRunes {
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

func (s *Service) AuthenticateVerifiedCustomer(ctx context.Context, token string) (User, error) {
	user, err := s.Authenticate(ctx, token)
	if err != nil {
		return User{}, err
	}
	if user.Role != "customer" || user.Status != "active" || user.PhoneE164 == "" || user.PhoneVerifiedAt == nil {
		return User{}, ErrUnauthenticated
	}
	return user, nil
}

func (s *Service) AuthenticateForPhoneVerification(ctx context.Context, token string) (User, error) {
	if s == nil || s.store == nil || token == "" || len(token) > 256 {
		return User{}, ErrUnauthenticated
	}
	session, err := s.store.SessionByTokenHash(ctx, hashToken(token))
	if err != nil || !s.clock.Now().Before(session.ExpiresAt) {
		return User{}, ErrUnauthenticated
	}
	user, err := s.store.UserByID(ctx, session.UserID)
	if err != nil || (user.Status != "active" && (user.Status != "pending_verification" || (user.Role != "customer" && !isStaffRole(user.Role)))) {
		return User{}, ErrUnauthenticated
	}
	user.PasswordHash = ""
	return user, nil
}

func (s *Service) GetUserByID(ctx context.Context, userID string) (User, error) {
	if s == nil || s.store == nil || strings.TrimSpace(userID) == "" || userID != strings.TrimSpace(userID) {
		return User{}, ErrUnauthenticated
	}
	user, err := s.store.UserByID(ctx, userID)
	if err != nil {
		return User{}, err
	}
	user.PasswordHash = ""
	return user, nil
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
func (s *Service) ListSessions(ctx context.Context, token string) ([]SessionInfo, error) {
	if s == nil || s.store == nil || token == "" || len(token) > 256 {
		return nil, ErrUnauthenticated
	}
	currentHash := hashToken(token)
	current, err := s.store.SessionByTokenHash(ctx, currentHash)
	if err != nil || !s.clock.Now().Before(current.ExpiresAt) {
		return nil, ErrUnauthenticated
	}
	store, ok := s.store.(SessionManagementStore)
	if !ok {
		return nil, errors.New("session management is not configured")
	}
	sessions, err := store.ActiveSessionsByUser(ctx, current.UserID)
	if err != nil {
		return nil, err
	}
	out := make([]SessionInfo, 0, len(sessions))
	for _, item := range sessions {
		effectiveExpiry := item.ExpiresAt
		if item.RefreshExpiresAt.After(effectiveExpiry) {
			effectiveExpiry = item.RefreshExpiresAt
		}
		if !s.clock.Now().Before(effectiveExpiry) {
			continue
		}
		out = append(out, SessionInfo{ID: item.TokenHash, ExpiresAt: effectiveExpiry, CreatedAt: item.CreatedAt, Current: item.TokenHash == currentHash, UserAgent: item.UserAgent, IPAddress: item.IPAddress})
	}
	return out, nil
}
func (s *Service) RevokeSession(ctx context.Context, token, sessionID string) error {
	if s == nil || s.store == nil || token == "" || len(token) > 256 || len(sessionID) != 64 {
		return ErrUnauthenticated
	}
	current, err := s.store.SessionByTokenHash(ctx, hashToken(token))
	if err != nil || !s.clock.Now().Before(current.ExpiresAt) {
		return ErrUnauthenticated
	}
	store, ok := s.store.(SessionManagementStore)
	if !ok {
		return errors.New("session management is not configured")
	}
	return store.RevokeOwnedSession(ctx, sessionID, current.UserID)
}
func (s *Service) LogoutAll(ctx context.Context, token string) error {
	if s == nil || s.store == nil || token == "" || len(token) > 256 {
		return ErrUnauthenticated
	}
	session, err := s.store.SessionByTokenHash(ctx, hashToken(token))
	if err != nil || !s.clock.Now().Before(session.ExpiresAt) {
		return ErrUnauthenticated
	}
	store, ok := s.store.(SessionRevocationStore)
	if !ok {
		return errors.New("session revocation is not configured")
	}
	return store.RevokeAllSessionsWithAudit(ctx, session.UserID)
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


// CompletePreAuthPhoneLogin resolves an already-verified phone against the
// authoritative user store. Unknown phones receive no identity or session;
// inactive accounts and unprovisioned roles cannot authenticate.
func (s *Service) CompletePreAuthPhoneLogin(ctx context.Context, verifiedPhone string) (Result, error) {
	if s == nil || s.store == nil || len(verifiedPhone) != 13 || !strings.HasPrefix(verifiedPhone, "+9677") {
		return Result{}, ErrInvalidCredentials
	}
	for _, digit := range verifiedPhone[5:] {
		if digit < '0' || digit > '9' { return Result{}, ErrInvalidCredentials }
	}
	store, ok := s.store.(PreAuthPhoneStore)
	if !ok { return Result{}, errors.New("pre-auth phone lookup is not configured") }
	user, found, err := store.ResolvePreAuthPhone(ctx, verifiedPhone)
	if err != nil { return Result{}, fmt.Errorf("resolve verified phone: %w", err) }
	if !found {
		onboardingStore, supported := s.store.(ProvisionalPhoneOnboardingStore)
		if !supported {
			return Result{}, errors.New("phone onboarding is not configured")
		}
		userID, err := randomToken(18)
		if err != nil {
			return Result{}, fmt.Errorf("generate provisional user id: %w", err)
		}
		continuationID, err := randomToken(18)
		if err != nil {
			return Result{}, fmt.Errorf("generate onboarding continuation id: %w", err)
		}
		continuationToken, err := randomToken(32)
		if err != nil {
			return Result{}, fmt.Errorf("generate onboarding continuation token: %w", err)
		}
		placeholderPassword, err := randomToken(32)
		if err != nil {
			return Result{}, fmt.Errorf("generate provisional credential: %w", err)
		}
		passwordHash, err := HashPassword(placeholderPassword)
		if err != nil {
			return Result{}, fmt.Errorf("hash provisional credential: %w", err)
		}
		now := s.clock.Now().UTC().Truncate(time.Microsecond)
		expiresAt := now.Add(10 * time.Minute)
		verifiedAt := now
		provisional := User{
			ID: userID, PhoneE164: verifiedPhone, PhoneVerifiedAt: &verifiedAt,
			Role: "customer", Status: "pending_verification", PasswordHash: passwordHash, CreatedAt: now,
		}
		created, err := onboardingStore.CreateProvisionalPhoneUser(ctx, provisional, continuationID, hashToken(continuationToken), now, expiresAt)
		if err != nil {
			return Result{}, fmt.Errorf("create provisional phone customer: %w", err)
		}
		created.PasswordHash = ""
		return Result{
			OnboardingRequired: true, OnboardingToken: continuationToken,
			OnboardingExpiresAt: expiresAt,
		}, nil
	}
	if user.PhoneE164 != verifiedPhone || user.PhoneVerifiedAt == nil {
		return Result{}, ErrInvalidCredentials
	}
	if user.Status == "pending_verification" && user.Role == "customer" {
		onboardingStore, supported := s.store.(ProvisionalPhoneOnboardingStore)
		if !supported {
			return Result{}, errors.New("phone onboarding continuation refresh is not configured")
		}
		continuationID, err := randomToken(18)
		if err != nil { return Result{}, fmt.Errorf("generate onboarding continuation id: %w",err) }
		continuationToken, err := randomToken(32)
		if err != nil { return Result{}, fmt.Errorf("generate onboarding continuation token: %w",err) }
		now := s.clock.Now().UTC().Truncate(time.Microsecond)
		expiresAt := now.Add(10*time.Minute)
		if err:=onboardingStore.RefreshProvisionalPhoneContinuation(ctx,user.ID,verifiedPhone,continuationID,hashToken(continuationToken),now,expiresAt);err!=nil {
			return Result{},fmt.Errorf("refresh onboarding continuation: %w",err)
		}
		return Result{OnboardingRequired:true,OnboardingToken:continuationToken,OnboardingExpiresAt:expiresAt},nil
	}
	if user.Status != "active" {
		return Result{}, ErrInvalidCredentials
	}
	switch user.Role {
	case "customer", "merchant", "agent", "operations", "admin":
	default:
		return Result{}, ErrInvalidCredentials
	}
	token, err := randomToken(32)
	if err != nil { return Result{}, err }
	refresh, err := randomToken(32)
	if err != nil { return Result{}, err }
	family, err := randomToken(32)
	if err != nil { return Result{}, err }
	now := s.clock.Now()
	expires := now.Add(sessionTTL)
	refreshExpires := now.Add(refreshSessionTTL)
	session := Session{TokenHash:hashToken(token), RefreshTokenHash:hashToken(refresh), FamilyID:hashToken(family), UserID:user.ID, ExpiresAt:expires, RefreshExpiresAt:refreshExpires}
	withSessionMetadata(ctx,&session)
	action := "auth.phone_preauth.login"
	if err := s.store.CreateSessionWithAudit(ctx,session,action,user.ID); err != nil {
		return Result{},fmt.Errorf("persist pre-auth phone login session: %w",err)
	}
	user.PasswordHash = ""
	return Result{User:user,Token:token,TokenType:"Bearer",ExpiresAt:expires,RefreshToken:refresh,RefreshExpiresAt:refreshExpires},nil
}
