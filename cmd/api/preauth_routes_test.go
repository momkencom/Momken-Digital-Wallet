package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/phoneverification"
)

type routePreAuthStore struct {
	*routePhoneStore
	challenge phoneverification.PreAuthChallenge
	consumed bool
}
func (s *routePreAuthStore) CreatePreAuthChallenge(_ context.Context,c phoneverification.PreAuthChallenge) error { s.challenge=c;return nil }
func (s *routePreAuthStore) MarkPreAuthAccepted(_ context.Context,id,msg string) error { s.challenge.Status=phoneverification.StatusAccepted;s.challenge.ProviderMessageID=msg;return nil }
func (s *routePreAuthStore) MarkPreAuthFailed(context.Context,string) error { s.challenge.Status=phoneverification.StatusFailed;return nil }
func (s *routePreAuthStore) MarkPreAuthUnknown(context.Context,string,string) error { s.challenge.Status=phoneverification.StatusUnknown;return nil }
func (s *routePreAuthStore) VerifyPreAuthChallenge(_ context.Context,id,phone,hash string,_ time.Time) error {
	if s.consumed || id!=s.challenge.ID || phone!=s.challenge.Phone || hash!=s.challenge.CodeHash || s.challenge.Status!=phoneverification.StatusAccepted { return phoneverification.ErrInvalidCode }
	s.consumed=true
	return nil
}
type routePreAuthSender struct { phone,code string }
func(s *routePreAuthSender) SendOTP(_ context.Context,phone,code string)(string,error){s.phone=phone;s.code=code;return "preauth-test-message",nil}
func(s *routePreAuthStore) unused(){}

func(s *routeAuthStore) ResolvePreAuthPhone(_ context.Context,phone string)(auth.User,bool,error){
	for _,user:=range s.users { if user.PhoneE164==phone { return user,true,nil } }
	return auth.User{},false,nil
}

func TestPreAuthRoutesAllowUnknownPhoneWithoutCreatingSession(t *testing.T) {
	authStore:=newRouteAuthStore()
	phoneStore:=&routePreAuthStore{routePhoneStore:&routePhoneStore{}}
	sender:=&routePreAuthSender{}
	phoneService:=phoneverification.NewService(phoneStore,sender,[]byte(strings.Repeat("s",32)),nil)
	authService:=auth.NewService(authStore,nil)
	mux:=http.NewServeMux();registerAuthRoutes(mux,authService,phoneService)

	request:=httptest.NewRequest(http.MethodPost,"/v1/auth/phone/preauth/otp",strings.NewReader(`{"phone":"777454765"}`))
	response:=httptest.NewRecorder();mux.ServeHTTP(response,request)
	if response.Code!=http.StatusAccepted { t.Fatalf("OTP request status %d: %s",response.Code,response.Body.String()) }
	if sender.phone!="967777454765" || len(sender.code)!=6 { t.Fatalf("unexpected WhatsApp delivery: %q %q",sender.phone,sender.code) }
	if strings.Contains(response.Body.String(),sender.code) { t.Fatal("OTP must not be returned") }
	if response.Header().Get("Cache-Control")!="no-store" { t.Fatal("OTP response must be no-store") }

	verify:=httptest.NewRequest(http.MethodPost,"/v1/auth/phone/preauth/verify",strings.NewReader(`{"phone":"777454765","challenge_id":"`+phoneStore.challenge.ID+`","code":"`+sender.code+`"}`))
	verified:=httptest.NewRecorder();mux.ServeHTTP(verified,verify)
	if verified.Code!=http.StatusOK { t.Fatalf("unknown phone verify status %d: %s",verified.Code,verified.Body.String()) }
	var body auth.Result
	if err:=json.Unmarshal(verified.Body.Bytes(),&body);err!=nil {t.Fatal(err)}
	if !body.OnboardingRequired || body.OnboardingToken=="" || body.Token!="" || body.RefreshToken!="" || body.User.ID!="" {
		t.Fatalf("unknown phone must receive only a restricted onboarding continuation: %+v",body)
	}
	if len(authStore.sessions)!=0 { t.Fatalf("unknown phone must not create sessions: %+v",authStore.sessions) }
	if len(authStore.users)!=1 {
		t.Fatalf("OTP-verified unknown phone must create exactly one provisional account: %+v",authStore.users)
	}
}

func TestPreAuthRoutesCreateSessionOnlyForExistingActiveUser(t *testing.T) {
	authStore:=newRouteAuthStore()
	user:=auth.User{ID:"active-customer",PhoneE164:"+967777454765",Role:"customer",Status:"active"}
	verifiedAt:=time.Now().UTC();user.PhoneVerifiedAt=&verifiedAt
	authStore.users[user.ID]=user
	phoneStore:=&routePreAuthStore{routePhoneStore:&routePhoneStore{}}
	sender:=&routePreAuthSender{}
	phoneService:=phoneverification.NewService(phoneStore,sender,[]byte(strings.Repeat("s",32)),nil)
	mux:=http.NewServeMux();registerAuthRoutes(mux,auth.NewService(authStore,nil),phoneService)

	start:=httptest.NewRecorder()
	mux.ServeHTTP(start,httptest.NewRequest(http.MethodPost,"/v1/auth/phone/preauth/otp",strings.NewReader(`{"phone":"777454765"}`)))
	if start.Code!=http.StatusAccepted {t.Fatalf("request failed: %d %s",start.Code,start.Body.String())}
	payload:=`{"phone":"777454765","challenge_id":"`+phoneStore.challenge.ID+`","code":"`+sender.code+`"}`
	finish:=httptest.NewRecorder()
	mux.ServeHTTP(finish,httptest.NewRequest(http.MethodPost,"/v1/auth/phone/preauth/verify",strings.NewReader(payload)))
	if finish.Code!=http.StatusOK {t.Fatalf("verify failed: %d %s",finish.Code,finish.Body.String())}
	var result auth.Result
	if err:=json.Unmarshal(finish.Body.Bytes(),&result);err!=nil {t.Fatal(err)}
	if result.Token=="" || result.RefreshToken=="" || result.User.ID!=user.ID || result.User.Role!="customer" {t.Fatalf("existing user did not receive stored identity session: %+v",result)}
	if len(authStore.sessions)!=1 {t.Fatalf("expected one session, got %d",len(authStore.sessions))}
}
