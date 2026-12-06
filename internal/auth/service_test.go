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
	sessions     map[string]Session
	revoked      map[string]bool
	audits       []string
}

func newMemoryStore() *memoryStore {
	return &memoryStore{usersByEmail: map[string]User{}, sessions: map[string]Session{}, revoked: map[string]bool{}}
}
func (m *memoryStore) CreateUserWithSession(_ context.Context, u User, s Session) (User, error) {
	if u.AccountNumber == "" {
		u.AccountNumber = "100000000001"
	}
	if _, ok := m.usersByEmail[u.Email]; ok {
		return User{}, ErrEmailAlreadyRegistered
	}
	m.usersByEmail[u.Email] = u
	m.sessions[s.TokenHash] = s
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
	for _, u := range m.usersByEmail {
		if u.ID == id {
			return u, nil
		}
	}
	return User{}, ErrInvalidCredentials
}
func (m *memoryStore) CreateSessionWithAudit(_ context.Context, s Session, action, _ string) error {
	m.sessions[s.TokenHash] = s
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
