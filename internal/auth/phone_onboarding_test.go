package auth

import (
	"context"
	"strings"
	"testing"
	"time"
)

type provisionalPhoneStore struct {
	*memoryStore
	created User
	continuationID string
	tokenHash string
	refreshedContinuationID string
	refreshedTokenHash string
	refreshCreatedAt time.Time
	refreshExpiresAt time.Time
	refreshCalls int
	createdAt time.Time
	expiresAt time.Time
}

func (s *provisionalPhoneStore) CreateProvisionalPhoneUser(_ context.Context, user User, continuationID, tokenHash string, createdAt, expiresAt time.Time) (User, error) {
	s.created = user
	s.continuationID = continuationID
	s.tokenHash = tokenHash
	s.createdAt = createdAt
	s.expiresAt = expiresAt
	s.usersByPhone[user.PhoneE164] = user
	return user, nil
}
func (s *provisionalPhoneStore) RefreshProvisionalPhoneContinuation(_ context.Context,userID,phone,continuationID,tokenHash string,createdAt,expiresAt time.Time)error{
	s.refreshCalls++
	s.refreshedContinuationID=continuationID
	s.refreshedTokenHash=tokenHash
	s.refreshCreatedAt=createdAt
	s.refreshExpiresAt=expiresAt
	if user,ok:=s.usersByPhone[phone];!ok || user.ID!=userID || user.Status!="pending_verification" || user.PhoneVerifiedAt==nil {
		return ErrInvalidCredentials
	}
	return nil
}

func TestCompletePreAuthPhoneLoginCreatesProvisionalCustomerAndOneTimeContinuation(t *testing.T) {
	store := &provisionalPhoneStore{memoryStore: newMemoryStore()}
	result, err := NewService(store, nil).CompletePreAuthPhoneLogin(context.Background(), "+967777454765")
	if err != nil {
		t.Fatal(err)
	}
	if !result.OnboardingRequired || result.OnboardingToken == "" {
		t.Fatalf("unknown verified phone must receive a restricted onboarding continuation: %+v", result)
	}
	if result.Token != "" || result.RefreshToken != "" || result.User.ID != "" {
		t.Fatalf("provisional customer must not receive a wallet session: %+v", result)
	}
	if store.created.ID == "" || store.created.Role != "customer" || store.created.Status != "pending_verification" {
		t.Fatalf("expected a provisional customer, got %+v", store.created)
	}
	if store.created.PhoneE164 != "+967777454765" || store.created.PhoneVerifiedAt == nil {
		t.Fatalf("provisional customer must be bound to the OTP-verified phone: %+v", store.created)
	}
	if store.created.Email != "" || store.created.PasswordHash == "" {
		t.Fatalf("provisional customer must not get a fabricated email or an empty password hash: %+v", store.created)
	}
	if len(store.sessions) != 0 {
		t.Fatalf("provisional onboarding must not create a session: %+v", store.sessions)
	}
	if store.continuationID == "" {
		t.Fatal("continuation record must have an identifier")
	}
	if len(store.tokenHash) != 64 || store.tokenHash == result.OnboardingToken || strings.Contains(result.OnboardingToken, store.tokenHash) {
		t.Fatalf("only a SHA-256 token hash should be persisted, got %q", store.tokenHash)
	}
	if !store.expiresAt.After(store.createdAt) || store.expiresAt.Sub(store.createdAt) > 15*time.Minute {
		t.Fatalf("continuation expiry must be short-lived: created=%s expires=%s", store.createdAt, store.expiresAt)
	}
	if result.OnboardingExpiresAt.IsZero() || !result.OnboardingExpiresAt.Equal(store.expiresAt) {
		t.Fatalf("response expiry must match persisted expiry: result=%s persisted=%s", result.OnboardingExpiresAt, store.expiresAt)
	}
}

func TestCompletePreAuthPhoneLoginDoesNotCreateProvisionalAccountForExistingPhone(t *testing.T) {
	store := &provisionalPhoneStore{memoryStore: newMemoryStore()}
	verified := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	existing := User{ID: "existing", PhoneE164: "+967777454765", PhoneVerifiedAt: &verified, Role: "customer", Status: "active"}
	store.usersByPhone[existing.PhoneE164] = existing

	result, err := NewService(store, nil).CompletePreAuthPhoneLogin(context.Background(), existing.PhoneE164)
	if err != nil {
		t.Fatal(err)
	}
	if result.OnboardingToken != "" || store.created.ID != "" {
		t.Fatalf("existing account must not be enrolled again: result=%+v created=%+v", result, store.created)
	}
	if result.Token == "" || result.RefreshToken == "" {
		t.Fatalf("existing active account should retain normal login: %+v", result)
	}
}

func TestCompletePreAuthPhoneLoginRenewsContinuationForPendingCustomer(t *testing.T) {
	store:=&provisionalPhoneStore{memoryStore:newMemoryStore()}
	verified:=time.Date(2026,12,16,0,0,0,0,time.UTC)
	user:=User{ID:"pending-customer",PhoneE164:"+967777454765",PhoneVerifiedAt:&verified,Role:"customer",Status:"pending_verification"}
	store.usersByPhone[user.PhoneE164]=user
	service:=NewService(store,nil)
	result,err:=service.CompletePreAuthPhoneLogin(context.Background(),user.PhoneE164)
	if err!=nil {t.Fatal(err)}
	if !result.OnboardingRequired || result.OnboardingToken=="" || result.Token!="" || result.RefreshToken!="" {
		t.Fatalf("pending customer must receive only a fresh continuation: %+v",result)
	}
	if store.refreshCalls!=1 || store.refreshedContinuationID=="" || len(store.refreshedTokenHash)!=64 {
		t.Fatalf("continuation was not rotated: %+v",store)
	}
	if store.refreshedTokenHash==result.OnboardingToken || !store.refreshExpiresAt.After(store.refreshCreatedAt) ||
		store.refreshExpiresAt.Sub(store.refreshCreatedAt)>10*time.Minute {
		t.Fatalf("continuation hash or expiry is invalid: %+v",store)
	}
	if len(store.sessions)!=0 {t.Fatalf("pending customer must never receive a session: %+v",store.sessions)}
}
