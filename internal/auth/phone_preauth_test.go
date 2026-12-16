package auth

import (
	"context"
	"testing"
	"time"
)

func (m *memoryStore) ResolvePreAuthPhone(_ context.Context, phone string) (User, bool, error) {
	u, ok := m.usersByPhone[phone]
	return u, ok, nil
}

func TestCompletePreAuthPhoneLoginCreatesSessionOnlyForActiveVerifiedAccounts(t *testing.T) {
	for _, role := range []string{"customer","merchant","agent","operations","admin"} {
		t.Run(role,func(t *testing.T){
			store:=newMemoryStore()
			verified:=time.Date(2026,12,16,0,0,0,0,time.UTC)
			user:=User{ID:"user-"+role,PhoneE164:"+967777454765",PhoneVerifiedAt:&verified,Role:role,Status:"active",CreatedAt:verified}
			store.usersByPhone[user.PhoneE164]=user
			result,err:=NewService(store,nil).CompletePreAuthPhoneLogin(context.Background(),user.PhoneE164)
			if err!=nil { t.Fatal(err) }
			if result.Token=="" || result.RefreshToken=="" || result.User.Role!=role { t.Fatalf("expected authoritative %s session, got %+v",role,result) }
			if len(store.sessions)!=1 { t.Fatalf("expected exactly one persisted session, got %d",len(store.sessions)) }
		})
	}
}

func TestCompletePreAuthPhoneLoginUnknownPhoneGetsRestrictedOnboardingOnly(t *testing.T) {
	store:=&provisionalPhoneStore{memoryStore:newMemoryStore()}
	result,err:=NewService(store,nil).CompletePreAuthPhoneLogin(context.Background(),"+967777454765")
	if err!=nil { t.Fatal(err) }
	if !result.OnboardingRequired || result.OnboardingToken=="" || result.Token!="" || result.RefreshToken!="" || result.User.ID!="" {
		t.Fatalf("unknown phone must receive only onboarding continuation: %+v",result)
	}
	if store.created.ID=="" || store.created.Status!="pending_verification" || store.created.PhoneVerifiedAt==nil {
		t.Fatalf("verified phone must create a provisional pending customer: %+v",store.created)
	}
	if len(store.sessions)!=0 { t.Fatalf("unknown phone must not create session: %+v",store.sessions) }
}

func TestCompletePreAuthPhoneLoginRejectsInactiveUnverifiedAndUnprovisionedUsers(t *testing.T) {
	verified:=time.Date(2026,12,16,0,0,0,0,time.UTC)
	cases:=[]User{
		{ID:"pending",PhoneE164:"+967777454765",PhoneVerifiedAt:&verified,Role:"customer",Status:"pending_verification"},
		{ID:"suspended",PhoneE164:"+967777454765",PhoneVerifiedAt:&verified,Role:"customer",Status:"suspended"},
		{ID:"unverified",PhoneE164:"+967777454765",Role:"customer",Status:"active"},
		{ID:"unknown-role",PhoneE164:"+967777454765",PhoneVerifiedAt:&verified,Role:"root",Status:"active"},
	}
	for _,user:=range cases {
		t.Run(user.ID,func(t *testing.T){
			store:=newMemoryStore();store.usersByPhone[user.PhoneE164]=user
			result,err:=NewService(store,nil).CompletePreAuthPhoneLogin(context.Background(),user.PhoneE164)
			if err==nil || result.Token!="" { t.Fatalf("ineligible account received a session: %+v err=%v",result,err) }
			if len(store.sessions)!=0 { t.Fatal("ineligible account must not create session") }
		})
	}
}

func TestCompletePreAuthPhoneLoginRejectsNonCanonicalPhone(t *testing.T) {
	store:=newMemoryStore()
	for _,phone:=range []string{"777454765","967777454765","+9676777454765","+9677774547650"} {
		if result,err:=NewService(store,nil).CompletePreAuthPhoneLogin(context.Background(),phone); err==nil || result.Token!="" {
			t.Errorf("invalid canonical phone %q accepted: %+v",phone,result)
		}
	}
}
