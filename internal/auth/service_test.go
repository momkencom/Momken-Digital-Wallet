package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type memoryStore struct {
	usersByEmail map[string]User
	usersByPhone map[string]User
	sessions     map[string]Session
	refresh      map[string]Session
	revoked      map[string]bool
	audits       []string
	refreshErr   error
	userErr      error
	rotateErr    error
}

func newMemoryStore() *memoryStore {
	return &memoryStore{usersByEmail: map[string]User{}, usersByPhone: map[string]User{}, sessions: map[string]Session{}, refresh: map[string]Session{}, revoked: map[string]bool{}}
}
func (m *memoryStore) CreateUserWithSession(_ context.Context, u User, s Session) (User, error) {
	if u.AccountNumber == "" {
		u.AccountNumber = "100000000001"
	}
	if _, ok := m.usersByEmail[u.Email]; ok {
		return User{}, ErrEmailAlreadyRegistered
	}
	m.usersByEmail[u.Email] = u
	if u.PhoneE164 != "" {
		m.usersByPhone[u.PhoneE164] = u
	}
	m.sessions[s.TokenHash] = s
	m.refresh[s.RefreshTokenHash] = s
	m.audits = append(m.audits, "auth.register")
	return u, nil
}
func (m *memoryStore) UserByEmail(_ context.Context, email string) (User, error) {
	u, ok := m.usersByEmail[email]
	if !ok {
		return User{}, ErrInvalidCredentials
	}
	return u, nil
}
func (m *memoryStore) UserByID(_ context.Context, id string) (User, error) {
	if m.userErr != nil {
		return User{}, m.userErr
	}
	for _, u := range m.usersByEmail {
		if u.ID == id {
			return u, nil
		}
	}
	return User{}, ErrInvalidCredentials
}
func (m *memoryStore) CreateSessionWithAudit(_ context.Context, s Session, action, _ string) error {
	m.sessions[s.TokenHash] = s
	m.refresh[s.RefreshTokenHash] = s
	m.audits = append(m.audits, action)
	return nil
}
func (m *memoryStore) SessionByTokenHash(_ context.Context, h string) (Session, error) {
	s, ok := m.sessions[h]
	if !ok || m.revoked[h] {
		return Session{}, ErrUnauthenticated
	}
	return s, nil
}
func (m *memoryStore) RevokeSessionWithAudit(_ context.Context, h, _ string) error {
	m.revoked[h] = true
	m.audits = append(m.audits, "auth.logout")
	return nil
}

func (m *memoryStore) SessionByRefreshTokenHash(_ context.Context, hash string) (Session, error) {
	if m.refreshErr != nil {
		return Session{}, m.refreshErr
	}
	s, ok := m.refresh[hash]
	if !ok {
		return Session{}, ErrUnauthenticated
	}
	if m.revoked[s.TokenHash] {
		now := time.Now().UTC()
		s.RevokedAt = &now
	}
	return s, nil
}
func (m *memoryStore) RotateSessionWithAudit(_ context.Context, oldRefreshHash string, next Session, userID string) error {
	if m.rotateErr != nil {
		return m.rotateErr
	}
	old, ok := m.refresh[oldRefreshHash]
	if !ok || old.UserID != userID || old.FamilyID != next.FamilyID || m.revoked[old.TokenHash] {
		return ErrUnauthenticated
	}
	m.revoked[old.TokenHash] = true
	m.sessions[next.TokenHash] = next
	m.refresh[next.RefreshTokenHash] = next
	m.audits = append(m.audits, "auth.refresh")
	return nil
}

func (m *memoryStore) UpdateDisplayNameWithAudit(_ context.Context, userID, name string) (User, error) {
	for email, user := range m.usersByEmail {
		if user.ID == userID && user.Role == "customer" && user.Status == "active" {
			user.DisplayName = name
			m.usersByEmail[email] = user
			m.audits = append(m.audits, "customer.profile.updated")
			return user, nil
		}
	}
	return User{}, ErrUnauthenticated
}

func (m *memoryStore) SetAlternateNumberWithAudit(_ context.Context, userID, number string) (User, error) {
	for _, u := range m.usersByEmail {
		if u.AlternateNumber == number {
			return User{}, ErrAlternateNumberTaken
		}
	}
	for email, u := range m.usersByEmail {
		if u.ID == userID && u.Role == "customer" && u.Status == "active" {
			if u.AlternateNumber != "" {
				return User{}, ErrAlternateNumberAlreadySet
			}
			u.AlternateNumber = number
			m.usersByEmail[email] = u
			m.audits = append(m.audits, "customer.alternate_number.created")
			return u, nil
		}
	}
	return User{}, ErrUnauthenticated
}

func (m *memoryStore) ChangePasswordAndRevokeSessions(_ context.Context, userID, oldHash, newHash string) error {
	for email, user := range m.usersByEmail {
		if user.ID == userID {
			if user.PasswordHash != oldHash {
				return ErrInvalidCredentials
			}
			user.PasswordHash = newHash
			m.usersByEmail[email] = user
			for hash, session := range m.sessions {
				if session.UserID == userID {
					m.revoked[hash] = true
				}
			}
			m.audits = append(m.audits, "auth.password_changed")
			return nil
		}
	}
	return ErrUnauthenticated
}

func (m *memoryStore) RevokeSessionFamilyWithAudit(_ context.Context, familyID, userID string) error {
	for _, session := range m.sessions {
		if session.UserID == userID && session.FamilyID == familyID {
			m.revoked[session.TokenHash] = true
		}
	}
	m.audits = append(m.audits, "auth.refresh_reuse_detected")
	return nil
}

func TestRegisterCreatesCustomerAndOpaqueSession(t *testing.T) {
	store := newMemoryStore()
	svc := NewService(store, testClock{time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)})
	result, err := svc.Register(context.Background(), " User@Example.com ", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if result.User.Email != "user@example.com" || result.User.Role != "customer" || result.User.AccountNumber != "100000000001" {
		t.Fatalf("unexpected user: %+v", result.User)
	}
	if result.Token == "" || strings.Contains(result.Token, result.User.ID) {
		t.Fatal("expected opaque bearer token")
	}
	stored := store.usersByEmail["user@example.com"]
	if stored.PasswordHash == "" || stored.PasswordHash == "a-long-password-123" {
		t.Fatal("password must be hashed")
	}
	if !strings.HasPrefix(stored.PasswordHash, "$argon2id$") {
		t.Fatalf("expected Argon2id PHC hash, got %q", stored.PasswordHash)
	}
	if len(store.sessions) != 1 {
		t.Fatalf("expected one persisted session, got %d", len(store.sessions))
	}
	if len(store.audits) != 1 || store.audits[0] != "auth.register" {
		t.Fatal("registration must record an audit event")
	}
}
func TestAlternateNumberCanBeChosenOnlyOnceAndMustBeUnique(t *testing.T) {
	store := newMemoryStore()
	svc := NewService(store, testClock{time.Now().UTC()})
	a, err := svc.Register(context.Background(), "alias-a@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	b, err := svc.Register(context.Background(), "alias-b@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetAlternateNumber(context.Background(), a.Token, "123456789"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected invalid length, got %v", err)
	}
	updated, err := svc.SetAlternateNumber(context.Background(), a.Token, "1234567890")
	if err != nil {
		t.Fatal(err)
	}
	if updated.AlternateNumber != "1234567890" {
		t.Fatalf("alias missing: %+v", updated)
	}
	if _, err := svc.SetAlternateNumber(context.Background(), b.Token, "١٢٣٤٥٦٧٨٩٠"); !errors.Is(err, ErrAlternateNumberTaken) {
		t.Fatalf("Arabic-Indic digits should normalize to the same alias, got %v", err)
	}
	if _, err := svc.SetAlternateNumber(context.Background(), b.Token, "1234567890"); !errors.Is(err, ErrAlternateNumberTaken) {
		t.Fatalf("expected uniqueness conflict, got %v", err)
	}
	if _, err := svc.SetAlternateNumber(context.Background(), a.Token, "0987654321"); !errors.Is(err, ErrAlternateNumberAlreadySet) {
		t.Fatalf("expected immutable value, got %v", err)
	}
}

func TestLoginAuthenticatesAndRejectsWrongPassword(t *testing.T) {
	store := newMemoryStore()
	svc := NewService(store, testClock{time.Now().UTC()})
	if _, err := svc.Register(context.Background(), "user@example.com", "a-long-password-123"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Login(context.Background(), "USER@example.com", "wrong-password-123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected generic invalid credentials, got %v", err)
	}
	result, err := svc.Login(context.Background(), "USER@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if result.Token == "" || result.User.Email != "user@example.com" {
		t.Fatalf("unexpected login result: %+v", result)
	}
}
func TestAuthenticateAndLogoutRevokeSession(t *testing.T) {
	store := newMemoryStore()
	svc := NewService(store, testClock{time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)})
	created, err := svc.Register(context.Background(), "user@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	user, err := svc.Authenticate(context.Background(), created.Token)
	if err != nil || user.ID != created.User.ID {
		t.Fatalf("authenticate: user=%+v err=%v", user, err)
	}
	if err := svc.Logout(context.Background(), created.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Authenticate(context.Background(), created.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected revoked session, got %v", err)
	}
	if store.audits[len(store.audits)-1] != "auth.logout" {
		t.Fatal("logout must record an audit event")
	}
}
func TestRegisterNeverAcceptsPrivilegedRoleFromInput(t *testing.T) {
	store := newMemoryStore()
	svc := NewService(store, testClock{time.Now().UTC()})
	result, err := svc.Register(context.Background(), "user@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if result.User.Role != "customer" {
		t.Fatalf("self-registration must not grant privileged role: %q", result.User.Role)
	}
}

type testClock struct{ now time.Time }

func (c testClock) Now() time.Time { return c.now }

func TestRefreshRotatesAccessAndRefreshTokensAndInvalidatesOldSession(t *testing.T) {
	store := newMemoryStore()
	clock := testClock{time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC)}
	service := NewService(store, clock)
	initial, err := service.Register(context.Background(), "refresh@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	rotated, err := service.Refresh(context.Background(), initial.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	if rotated.Token == "" || rotated.RefreshToken == "" || rotated.Token == initial.Token || rotated.RefreshToken == initial.RefreshToken {
		t.Fatal("refresh must issue new access and refresh credentials")
	}
	if _, err := service.Authenticate(context.Background(), initial.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("old access token must be invalidated after rotation: %v", err)
	}
	if _, err := service.Authenticate(context.Background(), rotated.Token); err != nil {
		t.Fatalf("new access token should authenticate before replay detection: %v", err)
	}
	if _, err := service.Refresh(context.Background(), initial.RefreshToken); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("old refresh token must be single-use: %v", err)
	}
	if _, err := service.Authenticate(context.Background(), rotated.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("reusing a rotated refresh token must revoke its session family: %v", err)
	}
}
func TestRefreshRejectsEmptyOrUnknownToken(t *testing.T) {
	service := NewService(newMemoryStore(), testClock{time.Now().UTC()})
	for _, token := range []string{"", "not-a-refresh-token"} {
		if _, err := service.Refresh(context.Background(), token); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("expected unauthenticated for invalid refresh token, got %v", err)
		}
	}
}

func TestRefreshSurfacesStorageFailuresInsteadOfMisreportingUnauthorized(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Now().UTC()})
	initial, err := service.Register(context.Background(), "refresh-errors@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	store.refreshErr = errors.New("database unavailable")
	if _, err := service.Refresh(context.Background(), initial.RefreshToken); err == nil || errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("database failure must not be reported as invalid credentials: %v", err)
	}
}

func TestRefreshRejectsSuspendedAccount(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Now().UTC()})
	initial, err := service.Register(context.Background(), "refresh-suspended@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	user := store.usersByEmail["refresh-suspended@example.com"]
	user.Status = "suspended"
	store.usersByEmail[user.Email] = user
	if _, err := service.Refresh(context.Background(), initial.RefreshToken); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("suspended account must not refresh: %v", err)
	}
}

func TestChangePasswordUpdatesHashAndRevokesEverySession(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Now().UTC()})
	initial, err := service.Register(context.Background(), "password-change@example.com", "old-password-123")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Login(context.Background(), "password-change@example.com", "old-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.ChangePassword(context.Background(), initial.Token, "old-password-123", "new-password-456"); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Authenticate(context.Background(), initial.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("password change must revoke current session: %v", err)
	}
	if _, err := service.Authenticate(context.Background(), second.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("password change must revoke other sessions: %v", err)
	}
	if _, err := service.Login(context.Background(), "password-change@example.com", "old-password-123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password must stop working: %v", err)
	}
	if _, err := service.Login(context.Background(), "password-change@example.com", "new-password-456"); err != nil {
		t.Fatalf("new password should work: %v", err)
	}
	audited := false
	for _, action := range store.audits {
		if action == "auth.password_changed" {
			audited = true
			break
		}
	}
	if !audited {
		t.Fatal("password change must be audited")
	}
}

func TestChangePasswordRejectsWrongCurrentAndReusedPassword(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Now().UTC()})
	initial, err := service.Register(context.Background(), "password-reject@example.com", "old-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if err := service.ChangePassword(context.Background(), initial.Token, "wrong-password-123", "new-password-456"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong current password should be rejected: %v", err)
	}
	if err := service.ChangePassword(context.Background(), initial.Token, "old-password-123", "old-password-123"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("reusing the same password should be rejected: %v", err)
	}
}

func TestRegisterWithDisplayNameNormalizesAndPersistsCustomerName(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Now().UTC()})
	result, err := service.RegisterWithName(context.Background(), "profile-name@example.com", "long-password-123", "  Dawood Albarakani  ")
	if err != nil {
		t.Fatal(err)
	}
	if result.User.DisplayName != "Dawood Albarakani" {
		t.Fatalf("unexpected display name: %q", result.User.DisplayName)
	}
	if store.usersByEmail[result.User.Email].DisplayName != "Dawood Albarakani" {
		t.Fatal("display name was not persisted")
	}
}

func TestUpdateDisplayNameRequiresActiveCustomerSessionAndAudits(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Now().UTC()})
	created, err := service.Register(context.Background(), "profile-update@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	updated, err := service.UpdateDisplayName(context.Background(), created.Token, "  Customer One  ")
	if err != nil {
		t.Fatal(err)
	}
	if updated.DisplayName != "Customer One" {
		t.Fatalf("unexpected display name: %q", updated.DisplayName)
	}
	if store.audits[len(store.audits)-1] != "customer.profile.updated" {
		t.Fatal("profile update must be audited")
	}
	if _, err := service.UpdateDisplayName(context.Background(), "invalid-token", "Customer Two"); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("invalid session should fail: %v", err)
	}
}

func TestUpdateDisplayNameRejectsInvalidNames(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Now().UTC()})
	created, err := service.Register(context.Background(), "profile-invalid@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"", " ", "x", strings.Repeat("a", 81), "Customer\nAdmin"} {
		if _, err := service.UpdateDisplayName(context.Background(), created.Token, name); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("expected invalid input for %q, got %v", name, err)
		}
	}
}

func TestRegisterAndUpdateDisplayNameSupportArabic(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Now().UTC()})
	created, err := service.RegisterWithName(context.Background(), "arabic-profile@example.com", "long-password-123", "داوود البركاني")
	if err != nil {
		t.Fatal(err)
	}
	if created.User.DisplayName != "داوود البركاني" {
		t.Fatalf("Arabic display name was not preserved: %q", created.User.DisplayName)
	}
	updated, err := service.UpdateDisplayName(context.Background(), created.Token, "محمد أحمد")
	if err != nil {
		t.Fatal(err)
	}
	if updated.DisplayName != "محمد أحمد" {
		t.Fatalf("Arabic profile update failed: %q", updated.DisplayName)
	}
}

func TestUpdateDisplayNameDoesNotAllowNonCustomerAccounts(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Now().UTC()})
	created, err := service.Register(context.Background(), "non-customer-profile@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	user := store.usersByEmail[created.User.Email]
	user.Role = "admin"
	store.usersByEmail[user.Email] = user
	if _, err := service.UpdateDisplayName(context.Background(), created.Token, "Customer Name"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("non-customer profile update must be rejected: %v", err)
	}
}

func (m *memoryStore) UserByPhone(_ context.Context, phone string) (User, error) {
	u, ok := m.usersByPhone[phone]
	if !ok {
		return User{}, ErrInvalidCredentials
	}
	return u, nil
}

func TestPhoneOTPLoginCreatesSessionWithoutPassword(t *testing.T) {
	clock := testClock{time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)}
	store := newMemoryStore()
	user := User{ID: "phone-user", PhoneE164: "+967777454765", PhoneVerifiedAt: ptrTime(clock.Now()), Role: "customer", Status: "active", Email: "phone-user@example.com", CreatedAt: clock.Now()}
	store.usersByPhone[user.PhoneE164] = user
	service := NewService(store, clock)
	result, err := service.LoginWithVerifiedPhone(context.Background(), user.PhoneE164)
	if err != nil {
		t.Fatal(err)
	}
	if result.Token == "" || result.User.ID != user.ID {
		t.Fatalf("unexpected login result: %+v", result)
	}
	if !result.ExpiresAt.Equal(clock.Now().Add(5 * time.Minute)) {
		t.Fatalf("OTP login session must expire after five minutes, got %s", result.ExpiresAt)
	}
	if result.RefreshToken != "" {
		t.Fatal("OTP login must not issue a long-lived refresh token that bypasses the app lock")
	}
}

func TestPhoneOTPLoginRejectsUnverifiedOrInactivePhone(t *testing.T) {
	store := newMemoryStore()
	store.usersByPhone["+967777454765"] = User{ID: "unverified", PhoneE164: "+967777454765", Role: "customer", Status: "active"}
	service := NewService(store, nil)
	if _, err := service.LoginWithVerifiedPhone(context.Background(), "+967777454765"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected unverified phone rejected, got %v", err)
	}
}

func ptrTime(value time.Time) *time.Time { return &value }

func TestRegisterWithPhoneStoresNormalizedPhoneAndPasswordLoginWorks(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)})
	created, err := service.RegisterWithPhone(context.Background(), "777454765", "long-password-123", "Wallet Tester")
	if err != nil {
		t.Fatal(err)
	}
	if created.User.PhoneE164 != "+967777454765" || created.User.PhoneVerifiedAt != nil {
		t.Fatalf("unexpected phone registration state: %+v", created.User)
	}
	if _, err := service.LoginWithPhoneAndPassword(context.Background(), "777454765", "long-password-123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("unverified phone must not be eligible for password login: %v", err)
	}
	verifiedAt := time.Now().UTC()
	registered := store.usersByEmail[created.User.Email]
	registered.PhoneVerifiedAt = &verifiedAt
	store.usersByEmail[created.User.Email] = registered
	store.usersByPhone[registered.PhoneE164] = registered
	loggedIn, err := service.LoginWithPhoneAndPassword(context.Background(), "777454765", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if loggedIn.User.ID != created.User.ID || loggedIn.Token == "" || loggedIn.RefreshToken == "" {
		t.Fatalf("unexpected phone login result: %+v", loggedIn)
	}
	if _, err := service.LoginWithPhoneAndPassword(context.Background(), "777454765", "wrong-password-123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("wrong password should fail: %v", err)
	}
}

func (m *memoryStore) CreatePhoneUserWithSession(_ context.Context, u User, session Session) (User, error) {
	if _, exists := m.usersByPhone[u.PhoneE164]; exists {
		return User{}, ErrInvalidCredentials
	}
	u.AccountNumber = "100000000001"
	m.usersByEmail[u.Email] = u
	m.usersByPhone[u.PhoneE164] = u
	m.sessions[session.TokenHash] = session
	m.refresh[session.RefreshTokenHash] = session
	return u, nil
}
