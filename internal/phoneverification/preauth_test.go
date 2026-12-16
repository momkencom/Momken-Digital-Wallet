package phoneverification

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakePreAuthStore struct {\n\t*fakeStore
	challenge PreAuthChallenge
	createErr error
	verifyErr error
	accepted bool
	failed bool
	unknown bool
	consumed bool
}

func (s *fakePreAuthStore) CreatePreAuthChallenge(_ context.Context, c PreAuthChallenge) error {
	if s.createErr != nil { return s.createErr }
	s.challenge = c
	return nil
}
func (s *fakePreAuthStore) MarkPreAuthAccepted(_ context.Context, id, messageID string) error {
	if id != s.challenge.ID { return ErrInvalidCode }
	s.accepted = true
	s.challenge.Status = StatusAccepted
	s.challenge.ProviderMessageID = messageID
	return nil
}
func (s *fakePreAuthStore) MarkPreAuthFailed(_ context.Context, id string) error {
	s.failed = true
	s.challenge.Status = StatusFailed
	return nil
}
func (s *fakePreAuthStore) MarkPreAuthUnknown(_ context.Context, id, messageID string) error {
	s.unknown = true
	s.challenge.Status = StatusUnknown
	return nil
}
func (s *fakePreAuthStore) VerifyPreAuthChallenge(_ context.Context, id, phone, hash string, _ time.Time) error {
	if s.verifyErr != nil { return s.verifyErr }
	if id != s.challenge.ID || phone != s.challenge.Phone || s.challenge.Status != StatusAccepted || s.consumed || hash != s.challenge.CodeHash {
		return ErrInvalidCode
	}
	s.consumed = true
	return nil
}

func TestRequestPreAuthLoginSendsOTPWithoutUserIdentity(t *testing.T) {
	store := &fakePreAuthStore{}
	sender := &fakeSender{messageID:"wa-preauth"}
	service := NewService(store, sender, []byte(strings.Repeat("s",32)), fixedClock{time.Date(2026,12,16,0,0,0,0,time.UTC)})
	got, err := service.RequestPreAuthLogin(context.Background(), "777454765")
	if err != nil { t.Fatal(err) }
	if got.ChallengeID == "" || got.DeliveryStatus != StatusAccepted { t.Fatalf("unexpected result: %+v",got) }
	if sender.phone != "967777454765" || len(sender.code) != 6 { t.Fatalf("unexpected WhatsApp destination/code: %q %q",sender.phone,sender.code) }
	if store.challenge.Phone != "+967777454765" || store.challenge.CodeHash == "" || store.challenge.CodeHash == sender.code {
		t.Fatalf("unsafe preauth challenge persistence: %+v",store.challenge)
	}
	if store.challenge.ID == "" || store.challenge.Status != StatusAccepted { t.Fatalf("challenge not accepted: %+v",store.challenge) }
}

func TestRequestPreAuthLoginRejectsNonLocalNumbers(t *testing.T) {
	for _, phone := range []string{"77745476","7774547650","677454765","+967777454765","967777454765","777 454765","٧٧٧٤٥٤٧٦٥"} {
		store,sender := &fakePreAuthStore{},&fakeSender{}
		service := NewService(store,sender,[]byte(strings.Repeat("s",32)),nil)
		if _,err:=service.RequestPreAuthLogin(context.Background(),phone); !errors.Is(err,ErrInvalidPhone) { t.Errorf("%q: expected invalid phone, got %v",phone,err) }
		if sender.phone!="" { t.Errorf("%q: invalid phone was sent to provider",phone) }
	}
}

func TestVerifyPreAuthLoginIsPhoneBoundAndSingleUse(t *testing.T) {
	store := &fakePreAuthStore{}
	sender := &fakeSender{messageID:"wa-preauth"}
	service := NewService(store,sender,[]byte(strings.Repeat("s",32)),nil)
	request,err:=service.RequestPreAuthLogin(context.Background(),"777454765")
	if err!=nil { t.Fatal(err) }
	phone,err:=service.VerifyPreAuthLogin(context.Background(),request.ChallengeID,"777454765",sender.code)
	if err!=nil { t.Fatal(err) }
	if phone!="+967777454765" || !store.consumed { t.Fatalf("unexpected verified phone %q consumed=%t",phone,store.consumed) }
	if _,err=service.VerifyPreAuthLogin(context.Background(),request.ChallengeID,"777454765",sender.code); !errors.Is(err,ErrInvalidCode) {
		t.Fatalf("second use must fail, got %v",err)
	}
}

func TestVerifyPreAuthLoginRejectsWrongPhoneAndCode(t *testing.T) {
	store := &fakePreAuthStore{}
	sender := &fakeSender{messageID:"wa-preauth"}
	service := NewService(store,sender,[]byte(strings.Repeat("s",32)),nil)
	request,err:=service.RequestPreAuthLogin(context.Background(),"777454765")
	if err!=nil { t.Fatal(err) }
	if _,err=service.VerifyPreAuthLogin(context.Background(),request.ChallengeID,"777454766",sender.code); !errors.Is(err,ErrInvalidCode) {
		t.Fatalf("wrong phone must fail, got %v",err)
	}
	if _,err=service.VerifyPreAuthLogin(context.Background(),request.ChallengeID,"777454765","000000"); !errors.Is(err,ErrInvalidCode) {
		t.Fatalf("wrong code must fail, got %v",err)
	}
	if store.consumed { t.Fatal("invalid verification must not consume challenge") }
}

func TestVerifyPreAuthLoginRejectsExpiredOrExhaustedChallenge(t *testing.T) {
	for _, failure := range []error{ErrInvalidCode,ErrRateLimited} {
		store:=&fakePreAuthStore{verifyErr:failure}
		service:=NewService(store,&fakeSender{},[]byte(strings.Repeat("s",32)),nil)
		if _,err:=service.VerifyPreAuthLogin(context.Background(),"challenge","777454765","123456"); !errors.Is(err,ErrInvalidCode) {
			t.Fatalf("expired/locked challenge must be invalid, got %v",err)
		}
	}
}
