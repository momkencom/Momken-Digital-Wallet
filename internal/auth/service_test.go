package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakePhoneLoginIssuer struct {
	calls       int
	verifyCalls int
	result      PhoneLoginChallenge
	err         error
}

func (f *fakePhoneLoginIssuer) RequestLogin(context.Context, string, string) (PhoneLoginChallenge, error) {
	f.calls++
	if f.err != nil {
		return PhoneLoginChallenge{}, f.err
	}
	if f.result.ChallengeID == "" {
		f.result = PhoneLoginChallenge{ChallengeID: "test-login-challenge", DeliveryStatus: "accepted", ExpiresAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)}
	}
	return f.result, nil
}
func (f *fakePhoneLoginIssuer) VerifyLogin(context.Context, string, string, string, string) error {
	f.verifyCalls++
	return f.err
}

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
	if u.Role == "customer" && u.PhoneE164 == "" {
		verifiedAt := time.Now().UTC()
		u.PhoneE164 = "+967777454765"
		u.PhoneVerifiedAt = &verifiedAt
	}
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
func (m *memoryStore) RevokeAllSessionsWithAudit(_ context.Context, userID string) error {
	for hash, session := range m.sessions {
		if session.UserID == userID {
			m.revoked[hash] = true
		}
	}
	m.audits = append(m.audits, "auth.logout_all")
	return nil
}
func (m *memoryStore) RevokeSessionWithAudit(_ context.Context, h, _ string) error {
	m.revoked[h] = true
	m.audits = append(m.audits, "auth.logout")
	return nil
}

func (m *memoryStore) ActiveSessionsByUser(_ context.Context, userID string) ([]Session, error) {
	out := make([]Session, 0)
	for hash, session := range m.sessions {
		if session.UserID == userID && !m.revoked[hash] {
			out = append(out, session)
		}
	}
	return out, nil
}
func (m *memoryStore) RevokeOwnedSession(ctx context.Context, hash, userID string) error {
	session, ok := m.sessions[hash]
	if !ok || session.UserID != userID || m.revoked[hash] {
		return ErrUnauthenticated
	}
	return m.RevokeSessionWithAudit(ctx, hash, userID)
}
func (m *memoryStore) HasKnownDevice(_ context.Context, userID, userAgent string) (bool, error) {
	for _, session := range m.sessions {
		if session.UserID == userID && session.UserAgent == userAgent {
			return true, nil
		}
	}
	return false, nil
}
func (m *memoryStore) RevokeOtherSessionsWithAudit(_ context.Context, userID, currentHash string) (int64, error) {
	var count int64
	for hash, session := range m.sessions {
		if session.UserID == userID && hash != currentHash && !m.revoked[hash] {
			m.revoked[hash] = true
			count++
		}
	}
	m.audits = append(m.audits, "auth.sessions.others_revoked")
	return count, nil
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

func (m *memoryStore) ResetPasswordAndRevokeSessions(_ context.Context, userID, phone, newHash string) error {
	for email, user := range m.usersByEmail {
		if user.ID == userID && user.Status == "active" && user.PhoneVerifiedAt != nil && user.PhoneE164 == phone {
			user.PasswordHash = newHash
			m.usersByEmail[email] = user
			if user.PhoneE164 != "" {
				m.usersByPhone[user.PhoneE164] = user
			}
			for hash, session := range m.sessions {
				if session.UserID == userID {
					m.revoked[hash] = true
				}
			}
			m.audits = append(m.audits, "auth.password_recovered")
			return nil
		}
	}
	return ErrUnauthenticated
}

func (m *memoryStore) ChangePasswordAndRevokeSessions(_ context.Context, userID, oldHash, newHash string) error {
	for email, user := range m.usersByEmail {
		if user.ID == userID {
			if user.PasswordHash != oldHash {
				return ErrInvalidCredentials
			}
			user.PasswordHash = newHash
			m.usersByEmail[email] = user
			if user.PhoneE164 != "" {
				m.usersByPhone[user.PhoneE164] = user
			}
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

func loginRegisteredFixture(t *testing.T, service *Service, store *memoryStore, fixtureKey, password string) (Result, error) {
	t.Helper()
	user, ok := store.usersByEmail[strings.ToLower(fixtureKey)]
	if !ok {
		user, ok = store.usersByEmail[fixtureKey]
	}
	if !ok {
		t.Fatalf("test fixture %q not found", fixtureKey)
	}
	return service.LoginWithPhoneAndPassword(t.Context(), user.PhoneE164, password)
}

func TestLoginAuthenticatesAndRequiresPhoneMFA(t *testing.T) {
	store := newMemoryStore()
	svc := NewService(store, testClock{time.Now().UTC()})
	svc.SetPhoneLoginChallengeIssuer(&fakePhoneLoginIssuer{})
	if _, err := svc.Register(context.Background(), "user@example.com", "a-long-password-123"); err != nil {
		t.Fatal(err)
	}
	if _, err := loginRegisteredFixture(t, svc, store, "user@example.com", "wrong-password-123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected generic invalid credentials, got %v", err)
	}
	challenge, err := loginRegisteredFixture(t, svc, store, "user@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if !challenge.MFARequired || challenge.ChallengeID == "" || challenge.Token != "" || challenge.RefreshToken != "" {
		t.Fatalf("customer login must return an MFA challenge only: %+v", challenge)
	}
	user := store.usersByEmail["user@example.com"]
	result, err := svc.CompletePhoneLogin(context.Background(), challenge.ChallengeID, user.PhoneE164, "123456")
	if err != nil {
		t.Fatal(err)
	}
	if result.Token == "" || result.User.Email != "user@example.com" {
		t.Fatalf("unexpected completed login result: %+v", result)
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
	service.SetPhoneLoginChallengeIssuer(&fakePhoneLoginIssuer{})
	initial, err := service.Register(context.Background(), "password-change@example.com", "old-password-123")
	if err != nil {
		t.Fatal(err)
	}
	secondChallenge, err := loginRegisteredFixture(t, service, store, "password-change@example.com", "old-password-123")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.CompletePhoneLogin(context.Background(), secondChallenge.ChallengeID, store.usersByEmail["password-change@example.com"].PhoneE164, "123456")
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
	if _, err := loginRegisteredFixture(t, service, store, "password-change@example.com", "old-password-123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password must stop working: %v", err)
	}
	newChallenge, err := loginRegisteredFixture(t, service, store, "password-change@example.com", "new-password-456")
	if err != nil || !newChallenge.MFARequired {
		t.Fatalf("new password should reach MFA: challenge=%+v err=%v", newChallenge, err)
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

func TestVerifiedPhoneMFALoginCreatesFullSessionAndRefreshToken(t *testing.T) {
	clock := testClock{time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)}
	store := newMemoryStore()
	user := User{ID: "phone-user", PhoneE164: "+967777454765", PhoneVerifiedAt: ptrTime(clock.Now()), Role: "customer", Status: "active", Email: "phone-user@example.com", CreatedAt: clock.Now()}
	store.usersByPhone[user.PhoneE164] = user
	store.usersByEmail[user.Email] = user
	service := NewService(store, clock)
	issuer := &fakePhoneLoginIssuer{}
	service.SetPhoneLoginChallengeIssuer(issuer)
	result, err := service.CompletePhoneLogin(context.Background(), "challenge-1", user.PhoneE164, "123456")
	if err != nil {
		t.Fatal(err)
	}
	if result.Token == "" || result.User.ID != user.ID {
		t.Fatalf("unexpected login result: %+v", result)
	}
	if !result.ExpiresAt.Equal(clock.Now().Add(sessionTTL)) {
		t.Fatalf("MFA login access session must use standard TTL, got %s", result.ExpiresAt)
	}
	if result.RefreshToken == "" || !result.RefreshExpiresAt.Equal(clock.Now().Add(refreshSessionTTL)) {
		t.Fatal("MFA login must issue a standard refresh token")
	}
	if issuer.verifyCalls != 1 {
		t.Fatal("session must only be issued after the challenge verifier succeeds")
	}
	if _, err := service.Authenticate(context.Background(), result.Token); err != nil {
		t.Fatalf("new OTP access token should authenticate: %v", err)
	}
}

func TestVerifiedPhoneMFASessionExpiresAtStandardAccessTTL(t *testing.T) {
	start := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	store := newMemoryStore()
	user := User{ID: "phone-expiry-user", PhoneE164: "+967777454765", PhoneVerifiedAt: ptrTime(start), Role: "customer", Status: "active", Email: "phone-expiry@example.com", CreatedAt: start}
	store.usersByPhone[user.PhoneE164] = user
	service := NewService(store, testClock{start})
	service.SetPhoneLoginChallengeIssuer(&fakePhoneLoginIssuer{})
	result, err := service.CompletePhoneLogin(context.Background(), "challenge-1", user.PhoneE164, "123456")
	if err != nil {
		t.Fatal(err)
	}
	expiredService := NewService(store, testClock{start.Add(sessionTTL + time.Second)})
	if _, err := expiredService.Authenticate(context.Background(), result.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("MFA access token must expire at the standard session TTL: %v", err)
	}
}

func TestPhoneOTPLoginRejectsUnverifiedOrInactivePhone(t *testing.T) {
	store := newMemoryStore()
	store.usersByPhone["+967777454765"] = User{ID: "unverified", PhoneE164: "+967777454765", Role: "customer", Status: "active"}
	service := NewService(store, nil)
	service.SetPhoneLoginChallengeIssuer(&fakePhoneLoginIssuer{})
	if _, err := service.CompletePhoneLogin(context.Background(), "challenge-1", "+967777454765", "123456"); !errors.Is(err, ErrInvalidCredentials) {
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
	restricted, err := service.LoginWithPhoneAndPassword(context.Background(), "777454765", "long-password-123")
	if err != nil || !restricted.MFAEnrollmentRequired || restricted.Token == "" || restricted.RefreshToken != "" {
		t.Fatalf("unverified customer may recover only a restricted enrollment session: result=%+v err=%v", restricted, err)
	}
	if _, err := service.Authenticate(context.Background(), restricted.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("unverified customer enrollment token must not authorize wallet APIs: %v", err)
	}
	verifiedAt := time.Now().UTC()
	registered := store.usersByEmail[created.User.Email]
	registered.PhoneVerifiedAt = &verifiedAt
	registered.Status = "active"
	store.usersByEmail[created.User.Email] = registered
	store.usersByPhone[registered.PhoneE164] = registered
	issuer := &fakePhoneLoginIssuer{result: PhoneLoginChallenge{ChallengeID: "challenge-1", DeliveryStatus: "accepted", ExpiresAt: time.Date(2026, 12, 8, 12, 5, 0, 0, time.UTC)}}
	service.SetPhoneLoginChallengeIssuer(issuer)
	loggedIn, err := service.LoginWithPhoneAndPassword(context.Background(), "777454765", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if !loggedIn.MFARequired || loggedIn.Token != "" || loggedIn.RefreshToken != "" || loggedIn.ChallengeID != "challenge-1" || issuer.calls != 1 {
		t.Fatalf("phone password login must require OTP and issue no session: %+v calls=%d", loggedIn, issuer.calls)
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

func TestPhonePasswordLoginWithVerifiedPhoneRequiresMFA(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)})
	created, err := service.Register(context.Background(), "email-phone-mfa@example.com", "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	verifiedAt := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)
	user := store.usersByEmail[created.User.Email]
	user.PhoneE164 = "+967777454765"
	user.PhoneVerifiedAt = &verifiedAt
	store.usersByEmail[user.Email] = user
	store.usersByPhone[user.PhoneE164] = user
	issuer := &fakePhoneLoginIssuer{result: PhoneLoginChallenge{ChallengeID: "email-mfa-challenge", DeliveryStatus: "accepted", ExpiresAt: time.Date(2026, 12, 8, 12, 5, 0, 0, time.UTC)}}
	service.SetPhoneLoginChallengeIssuer(issuer)
	result, err := loginRegisteredFixture(t, service, store, user.Email, "long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if !result.MFARequired || result.ChallengeID != "email-mfa-challenge" || result.Token != "" || result.RefreshToken != "" || issuer.calls != 1 {
		t.Fatalf("email login must not bypass verified-phone MFA: %+v calls=%d", result, issuer.calls)
	}
}

func TestPhoneLoginDoesNotIssueSessionWhenChallengeVerificationFails(t *testing.T) {
	store := newMemoryStore()
	clock := testClock{time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)}
	user := User{ID: "otp-failure-user", PhoneE164: "+967777454765", PhoneVerifiedAt: ptrTime(clock.Now()), Role: "customer", Status: "active", Email: "otp-failure@example.com", CreatedAt: clock.Now()}
	store.usersByPhone[user.PhoneE164] = user
	store.usersByEmail[user.Email] = user
	issuer := &fakePhoneLoginIssuer{err: ErrInvalidMFAChallenge}
	service := NewService(store, clock)
	service.SetPhoneLoginChallengeIssuer(issuer)
	if _, err := service.CompletePhoneLogin(context.Background(), "wrong-challenge", user.PhoneE164, "123456"); !errors.Is(err, ErrInvalidMFAChallenge) {
		t.Fatalf("invalid challenge must fail login: %v", err)
	}
	if len(store.sessions) != 0 {
		t.Fatalf("invalid challenge must not create a session: %d", len(store.sessions))
	}
}

func TestPhoneRegistrationDoesNotActivateAccountBeforeOTPVerification(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, nil)
	created, err := service.RegisterWithPhone(context.Background(), "777454765", "long-password-123", "Wallet Tester")
	if err != nil {
		t.Fatal(err)
	}
	if created.User.Status != "pending_verification" {
		t.Fatalf("phone registration must remain pending until OTP is verified, got status %q", created.User.Status)
	}
	if _, err := service.Authenticate(context.Background(), created.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("pending phone registration session must not authorize wallet APIs: %v", err)
	}
	if user, err := service.AuthenticateForPhoneVerification(context.Background(), created.Token); err != nil || user.ID != created.User.ID {
		t.Fatalf("pending session should only authenticate phone verification: user=%+v err=%v", user, err)
	}
}

func TestLogoutAllRevokesEverySessionForAuthenticatedUser(t *testing.T) {
	store := newMemoryStore()
	svc := NewService(store, testClock{time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)})
	svc.SetPhoneLoginChallengeIssuer(&fakePhoneLoginIssuer{})
	first, err := svc.Register(t.Context(), "logout-all@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	secondChallenge, err := loginRegisteredFixture(t, svc, store, "logout-all@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	second, err := svc.CompletePhoneLogin(t.Context(), secondChallenge.ChallengeID, store.usersByEmail["logout-all@example.com"].PhoneE164, "123456")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.LogoutAll(t.Context(), first.Token); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{first.Token, second.Token} {
		if _, err := svc.Authenticate(t.Context(), token); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("expected all sessions revoked, got %v", err)
		}
	}
	if store.audits[len(store.audits)-1] != "auth.logout_all" {
		t.Fatal("logout-all must be audited")
	}
}

func TestAuthenticateVerifiedCustomerRequiresVerifiedPhone(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)})
	created, err := service.RegisterWithPhone(context.Background(), "777454765", "Fintech-test-passphrase-2026", "Unverified Customer")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AuthenticateVerifiedCustomer(context.Background(), created.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("unverified customer must not pass the financial authorization gate: %v", err)
	}
	verifiedAt := time.Date(2026, 12, 8, 12, 1, 0, 0, time.UTC)
	user := store.usersByPhone[created.User.PhoneE164]
	user.PhoneVerifiedAt = &verifiedAt
	user.Status = "active"
	store.usersByPhone[user.PhoneE164] = user
	store.usersByEmail[user.Email] = user
	if got, err := service.AuthenticateVerifiedCustomer(context.Background(), created.Token); err != nil || got.ID != created.User.ID {
		t.Fatalf("verified customer should pass the financial authorization gate: user=%+v err=%v", got, err)
	}
}

func TestCustomerPhoneLoginFailsClosedWithoutVerifiedPhone(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Now().UTC()})
	created, err := service.Register(context.Background(), "unverified-email@example.com", "Fintech-test-passphrase-2026")
	if err != nil {
		t.Fatal(err)
	}
	user := store.usersByEmail[created.User.Email]
	user.PhoneE164 = ""
	user.PhoneVerifiedAt = nil
	store.usersByEmail[user.Email] = user
	if _, err := loginRegisteredFixture(t, service, store, user.Email, "Fintech-test-passphrase-2026"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("customer without verified phone must not log in: %v", err)
	}
}

func TestCustomerLoginFailsClosedWhenMFAProviderUnavailable(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, testClock{time.Now().UTC()})
	if _, err := service.Register(context.Background(), "mfa-unavailable@example.com", "Fintech-test-passphrase-2026"); err != nil {
		t.Fatal(err)
	}
	if _, err := loginRegisteredFixture(t, service, store, "mfa-unavailable@example.com", "Fintech-test-passphrase-2026"); !errors.Is(err, ErrMFAUnavailable) {
		t.Fatalf("missing second-factor provider must fail closed: %v", err)
	}
}

type fakePasswordRecoveryIssuer struct {
	requests       int
	verifies       int
	requestErr     error
	verifyErr      error
	deliveryStatus string
}

func (f *fakePasswordRecoveryIssuer) RequestPasswordRecovery(context.Context, string, string) (PhoneLoginChallenge, error) {
	f.requests++
	if f.requestErr != nil {
		return PhoneLoginChallenge{}, f.requestErr
	}
	status := f.deliveryStatus
	if status == "" {
		status = "accepted"
	}
	return PhoneLoginChallenge{ChallengeID: "recovery-challenge", DeliveryStatus: status, ExpiresAt: time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)}, nil
}
func (f *fakePasswordRecoveryIssuer) VerifyPasswordRecovery(context.Context, string, string, string, string) error {
	f.verifies++
	return f.verifyErr
}

func TestStaffPhoneLoginRequiresVerifiedPhoneMFA(t *testing.T) {
	store := newMemoryStore()
	created, err := store.CreateUserWithSession(context.Background(), User{
		ID: "staff-mfa", Email: "staff-mfa@example.com", Role: "admin", Status: "active",
		PhoneE164: "+967777454765", PhoneVerifiedAt: ptrTime(time.Now().UTC()),
		PasswordHash: mustHashPassword(t, "staff-password-123"),
	}, Session{TokenHash: hashToken("old-session"), UserID: "staff-mfa", ExpiresAt: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	_ = created
	service := NewService(store, testClock{time.Now().UTC()})
	issuer := &fakePhoneLoginIssuer{}
	service.SetPhoneLoginChallengeIssuer(issuer)
	result, err := loginRegisteredFixture(t, service, store, "staff-mfa@example.com", "staff-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if !result.MFARequired || result.Token != "" || result.ChallengeID == "" || issuer.calls != 1 {
		t.Fatalf("staff login must not issue a session before phone MFA: result=%+v calls=%d", result, issuer.calls)
	}
}

func TestPasswordRecoveryDoesNotReturnUnverifiableUnknownDeliveryChallenge(t *testing.T) {
	store := newMemoryStore()
	created, err := NewService(store, testClock{time.Now().UTC()}).Register(context.Background(), "recovery-unknown@example.com", "old-password-123")
	if err != nil {
		t.Fatal(err)
	}
	issuer := &fakePasswordRecoveryIssuer{deliveryStatus: "unknown"}
	service := NewService(store, testClock{time.Now().UTC()})
	service.SetPasswordRecoveryChallengeIssuer(issuer)
	phone := store.usersByEmail[created.User.Email].PhoneE164
	challenge, err := service.RequestPasswordRecovery(context.Background(), phone)
	if !errors.Is(err, ErrMFAUnavailable) {
		t.Fatalf("unknown provider outcome must not be presented as a usable recovery challenge: challenge=%+v err=%v", challenge, err)
	}
}

func TestPasswordRecoveryRequiresPurposeBoundOTPAndRevokesAllSessions(t *testing.T) {
	store := newMemoryStore()
	created, err := NewService(store, testClock{time.Now().UTC()}).Register(context.Background(), "recovery@example.com", "old-password-123")
	if err != nil {
		t.Fatal(err)
	}
	service := NewService(store, testClock{time.Now().UTC()})
	issuer := &fakePasswordRecoveryIssuer{}
	service.SetPasswordRecoveryChallengeIssuer(issuer)
	challenge, err := service.RequestPasswordRecovery(context.Background(), store.usersByEmail[created.User.Email].PhoneE164)
	if err != nil {
		t.Fatal(err)
	}
	if challenge.ChallengeID != "recovery-challenge" || issuer.requests != 1 {
		t.Fatalf("expected recovery challenge, got %+v", challenge)
	}
	if err := service.CompletePasswordRecovery(context.Background(), challenge.ChallengeID, store.usersByEmail[created.User.Email].PhoneE164, "123456", "new-password-456"); err != nil {
		t.Fatal(err)
	}
	if issuer.verifies != 1 {
		t.Fatal("recovery OTP must be verified exactly once")
	}
	if _, err := service.Authenticate(context.Background(), created.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("password recovery must revoke existing sessions: %v", err)
	}
	if _, err := loginRegisteredFixture(t, service, store, created.User.Email, "old-password-123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("old password must stop working: %v", err)
	}
	if _, err := loginRegisteredFixture(t, service, store, created.User.Email, "new-password-456"); !errors.Is(err, ErrMFAUnavailable) {
		t.Fatalf("new password must be accepted and proceed to login MFA: %v", err)
	}
}

func mustHashPassword(t *testing.T, password string) string {
	t.Helper()
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestPendingStaffLoginGetsPhoneEnrollmentOnlySession(t *testing.T) {
	store := newMemoryStore()
	user := User{ID: "pending-admin", Email: "pending-admin@example.com", PhoneE164: "+967777454765", Role: "admin", Status: "pending_verification", PasswordHash: mustHashPassword(t, "staff-password-123")}
	store.usersByEmail[user.Email] = user
	store.usersByPhone[user.PhoneE164] = user
	service := NewService(store, testClock{time.Now().UTC()})
	result, err := loginRegisteredFixture(t, service, store, user.Email, "staff-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if !result.MFAEnrollmentRequired || result.Token == "" || result.RefreshToken != "" {
		t.Fatalf("pending staff must receive only a short-lived enrollment session: %+v", result)
	}
	if _, err := service.Authenticate(context.Background(), result.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("enrollment session must not authorize normal APIs: %v", err)
	}
	if enrolled, err := service.AuthenticateForPhoneVerification(context.Background(), result.Token); err != nil || enrolled.ID != user.ID {
		t.Fatalf("enrollment session should only authorize phone verification: user=%+v err=%v", enrolled, err)
	}
}

func TestPasswordRecoveryRejectsReusingCurrentPasswordBeforeConsumingOTP(t *testing.T) {
	store := newMemoryStore()
	created, err := NewService(store, testClock{time.Now().UTC()}).Register(context.Background(), "recovery-reuse@example.com", "old-password-123")
	if err != nil {
		t.Fatal(err)
	}
	issuer := &fakePasswordRecoveryIssuer{}
	service := NewService(store, testClock{time.Now().UTC()})
	service.SetPasswordRecoveryChallengeIssuer(issuer)
	phone := store.usersByEmail[created.User.Email].PhoneE164
	if _, err := service.RequestPasswordRecovery(context.Background(), phone); err != nil {
		t.Fatal(err)
	}
	if err := service.CompletePasswordRecovery(context.Background(), "recovery-challenge", phone, "123456", "old-password-123"); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("reusing current password should be rejected: %v", err)
	}
	if issuer.verifies != 0 {
		t.Fatal("OTP should not be consumed when the new password is unchanged")
	}
}

func TestListSessionsReturnsOnlyCurrentUsersActiveSessions(t *testing.T) {
	store := newMemoryStore()
	svc := NewService(store, testClock{time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)})
	first, err := svc.Register(t.Context(), "sessions@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	secondHash := hashToken("another-device-token")
	store.sessions[secondHash] = Session{TokenHash: secondHash, UserID: first.User.ID, ExpiresAt: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)}
	otherHash := hashToken("other-user-token")
	store.sessions[otherHash] = Session{TokenHash: otherHash, UserID: "someone-else", ExpiresAt: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)}
	got, err := svc.ListSessions(t.Context(), first.Token)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("expected 2 own sessions, got %d", len(got))
	}
	for _, item := range got {
		if item.ID == otherHash {
			t.Fatal("leaked another user's session")
		}
	}
}

func TestRevokeSessionCannotRevokeAnotherUsersSession(t *testing.T) {
	store := newMemoryStore()
	svc := NewService(store, testClock{time.Now().UTC()})
	created, err := svc.Register(t.Context(), "sessions-owner@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	foreignHash := hashToken("foreign-session")
	store.sessions[foreignHash] = Session{TokenHash: foreignHash, UserID: "foreign-user", ExpiresAt: time.Now().Add(time.Hour)}
	if err := svc.RevokeSession(t.Context(), created.Token, foreignHash); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("expected ownership rejection, got %v", err)
	}
	if store.revoked[foreignHash] {
		t.Fatal("foreign session was revoked")
	}
}

func TestRegisterPersistsSessionDeviceMetadata(t *testing.T) {
	store := newMemoryStore()
	svc := NewService(store, testClock{time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)})
	ctx := context.WithValue(t.Context(), sessionMetadataContextKey{}, SessionMetadata{UserAgent: "MomkenWallet/1.0 Android 14", IPAddress: "203.0.113.8"})
	created, err := svc.RegisterWithName(ctx, "device-meta@example.com", "a-long-password-123", "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.ListSessions(ctx, created.Token)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].UserAgent != "MomkenWallet/1.0 Android 14" || got[0].IPAddress != "203.0.113.8" {
		t.Fatalf("expected session metadata, got %+v", got)
	}
}

func TestPhoneMFALoginFlagsAndAuditsNewDevice(t *testing.T) {
	store := newMemoryStore()
	clock := testClock{time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)}
	registerCtx := WithSessionMetadata(t.Context(), "MomkenWallet/1 Android 13", "192.0.2.10:1234")
	registered, err := NewService(store, clock).RegisterWithName(registerCtx, "new-device@example.com", "a-long-password-123", "")
	if err != nil {
		t.Fatal(err)
	}
	issuer := &fakePhoneLoginIssuer{}
	svc := NewService(store, clock)
	svc.SetPhoneLoginChallengeIssuer(issuer)
	loginCtx := WithSessionMetadata(t.Context(), "MomkenWallet/2 Android 14", "198.51.100.20:2345")
	result, err := svc.CompletePhoneLogin(loginCtx, "test-login-challenge", registered.User.PhoneE164, "123456")
	if err != nil {
		t.Fatal(err)
	}
	if !result.NewDevice {
		t.Fatal("expected new device login notice")
	}
	if len(store.audits) == 0 || store.audits[len(store.audits)-1] != "auth.new_device.login" {
		t.Fatalf("expected new-device audit event, got %v", store.audits)
	}
}

func TestPhoneMFALoginDoesNotFlagKnownDevice(t *testing.T) {
	store := newMemoryStore()
	clock := testClock{time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)}
	ctx := WithSessionMetadata(t.Context(), "MomkenWallet/1 Android 13", "192.0.2.10:1234")
	registered, err := NewService(store, clock).RegisterWithName(ctx, "known-device@example.com", "a-long-password-123", "")
	if err != nil {
		t.Fatal(err)
	}
	svc := NewService(store, clock)
	svc.SetPhoneLoginChallengeIssuer(&fakePhoneLoginIssuer{})
	result, err := svc.CompletePhoneLogin(ctx, "test-login-challenge", registered.User.PhoneE164, "123456")
	if err != nil {
		t.Fatal(err)
	}
	if result.NewDevice {
		t.Fatal("known device must not trigger new-device notice")
	}
}

func TestRevokeOtherSessionsKeepsCurrentSessionActive(t *testing.T) {
	store := newMemoryStore()
	svc := NewService(store, testClock{time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)})
	current, err := svc.Register(t.Context(), "revoke-others@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	otherHash := hashToken("other-device-session")
	store.sessions[otherHash] = Session{TokenHash: otherHash, UserID: current.User.ID, ExpiresAt: time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)}
	if count, err := svc.RevokeOtherSessions(t.Context(), current.Token); err != nil {
		t.Fatal(err)
	} else if count != 1 {
		t.Fatalf("expected one revoked session, got %d", count)
	}
	if store.revoked[otherHash] { /* expected */
	} else {
		t.Fatal("other session was not revoked")
	}
	if store.revoked[hashToken(current.Token)] {
		t.Fatal("current session must remain active")
	}
}

func TestListSessionsUsesRefreshExpiryWhenAccessTokenHasExpired(t *testing.T) {
	store := newMemoryStore()
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	svc := NewService(store, testClock{now})
	created, err := svc.Register(t.Context(), "refresh-session-list@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	refreshHash := hashToken("long-lived-refresh-session")
	store.sessions[refreshHash] = Session{TokenHash: refreshHash, UserID: created.User.ID, ExpiresAt: now.Add(-time.Minute), RefreshExpiresAt: now.Add(24 * time.Hour), CreatedAt: now.Add(-time.Hour)}
	sessions, err := svc.ListSessions(t.Context(), created.Token)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, session := range sessions {
		if session.ID == refreshHash {
			found = true
			if !session.ExpiresAt.Equal(now.Add(24 * time.Hour)) {
				t.Fatalf("expected refresh expiry, got %s", session.ExpiresAt)
			}
		}
	}
	if !found {
		t.Fatal("refreshable session with expired access token must remain visible")
	}
}

type fakeNewDeviceNotifier struct {
	calls     int
	user      User
	metadata  SessionMetadata
	sessionID string
	err       error
}

func (n *fakeNewDeviceNotifier) NotifyNewDevice(_ context.Context, user User, metadata SessionMetadata, sessionID string) error {
	n.calls++
	n.user = user
	n.metadata = metadata
	n.sessionID = sessionID
	return n.err
}

func TestPhoneMFALoginSendsNewDeviceSecurityNotice(t *testing.T) {
	store := newMemoryStore()
	clock := testClock{time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)}
	registered, err := NewService(store, clock).Register(WithSessionMetadata(t.Context(), "MomkenWallet/1", "192.0.2.1:443"), "notice-device@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	notifier := &fakeNewDeviceNotifier{}
	svc := NewService(store, clock)
	svc.SetNewDeviceNotifier(notifier)
	svc.SetPhoneLoginChallengeIssuer(&fakePhoneLoginIssuer{})
	ctx := WithSessionMetadata(t.Context(), "MomkenWallet/2", "198.51.100.8:443")
	result, err := svc.CompletePhoneLogin(ctx, "challenge", registered.User.PhoneE164, "123456")
	if err != nil {
		t.Fatal(err)
	}
	if !result.NewDevice || notifier.calls != 1 {
		t.Fatalf("expected one security notice for new device, result=%+v calls=%d", result, notifier.calls)
	}
	if notifier.user.ID != registered.User.ID || notifier.user.PhoneE164 != registered.User.PhoneE164 || notifier.metadata.UserAgent != "MomkenWallet/2" || notifier.metadata.IPAddress != "198.51.100.8" || notifier.sessionID == "" {
		t.Fatalf("notification context incomplete: %+v", notifier)
	}
}

func TestPhoneMFALoginNotificationFailureDoesNotBlockLogin(t *testing.T) {
	store := newMemoryStore()
	clock := testClock{time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)}
	registered, err := NewService(store, clock).Register(WithSessionMetadata(t.Context(), "OldDevice", "192.0.2.1:443"), "notice-failure@example.com", "a-long-password-123")
	if err != nil {
		t.Fatal(err)
	}
	notifier := &fakeNewDeviceNotifier{err: errors.New("provider unavailable")}
	svc := NewService(store, clock)
	svc.SetNewDeviceNotifier(notifier)
	svc.SetPhoneLoginChallengeIssuer(&fakePhoneLoginIssuer{})
	result, err := svc.CompletePhoneLogin(WithSessionMetadata(t.Context(), "NewDevice", "198.51.100.8:443"), "challenge", registered.User.PhoneE164, "123456")
	if err != nil || result.Token == "" || notifier.calls != 1 {
		t.Fatalf("notification failure must not block authenticated login: result=%+v calls=%d err=%v", result, notifier.calls, err)
	}
}

func TestPendingStaffPhoneLoginReturnsRestrictedEnrollmentToken(t *testing.T) {
	store := newMemoryStore()
	user := User{
		ID: "pending-phone-staff", PhoneE164: "+967777454765", Role: "admin",
		Status: "pending_verification", PasswordHash: mustHashPassword(t, "staff-password-123"),
	}
	store.usersByPhone[user.PhoneE164] = user
	service := NewService(store, testClock{time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)})
	result, err := service.LoginWithPhoneAndPassword(t.Context(), "777454765", "staff-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if !result.MFAEnrollmentRequired || result.Token == "" || result.RefreshToken != "" || result.User.ID != user.ID {
		t.Fatalf("pending staff phone login must return restricted enrollment token only: %+v", result)
	}
}

func TestPhoneOnlyLoginRejectsEmailIdentifier(t *testing.T) {
	store := newMemoryStore()
	user := User{
		ID: "phone-only-auth", Email: "legacy@example.com", PhoneE164: "+967777454765",
		PhoneVerifiedAt: ptrTime(time.Now().UTC()), Role: "customer", Status: "active",
		PasswordHash: mustHashPassword(t, "valid-password-123"),
	}
	store.usersByPhone[user.PhoneE164] = user
	store.usersByEmail[user.Email] = user
	issuer := &fakePhoneLoginIssuer{}
	service := NewService(store, testClock{time.Now().UTC()})
	service.SetPhoneLoginChallengeIssuer(issuer)

	if _, err := service.LoginWithPhoneAndPassword(t.Context(), user.Email, "valid-password-123"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("email must never be accepted as a login identifier: %v", err)
	}
	if issuer.calls != 0 {
		t.Fatalf("email login must not issue an OTP challenge, calls=%d", issuer.calls)
	}
}

func TestPendingCustomerCanReauthenticateOnlyForPhoneEnrollment(t *testing.T) {
	store := newMemoryStore()
	clock := testClock{time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)}
	service := NewService(store, clock)
	registered, err := service.RegisterWithPhone(t.Context(), "777454765", "customer-password-123", "Pending Customer")
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.LoginWithPhoneAndPassword(t.Context(), "777454765", "customer-password-123")
	if err != nil {
		t.Fatalf("pending customer should recover a restricted phone-enrollment session: %v", err)
	}
	if !result.MFAEnrollmentRequired || result.Token == "" || result.RefreshToken != "" || result.User.ID != registered.User.ID {
		t.Fatalf("pending customer must receive only a restricted enrollment token: %+v", result)
	}
	if _, err := service.Authenticate(t.Context(), result.Token); !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("restricted enrollment token must not authorize wallet APIs: %v", err)
	}
	if user, err := service.AuthenticateForPhoneVerification(t.Context(), result.Token); err != nil || user.ID != registered.User.ID {
		t.Fatalf("restricted token must authorize phone verification only: user=%+v err=%v", user, err)
	}
}
