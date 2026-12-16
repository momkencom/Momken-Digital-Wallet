package wallets

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type fakeCustomerActivationStore struct {
	begun bool
	completed bool
	beginErr error
	completeErr error
}
func (s *fakeCustomerActivationStore) BeginCustomerActivation(context.Context,string)error{
	s.begun=true
	return s.beginErr
}
func (s *fakeCustomerActivationStore) CompleteCustomerActivation(context.Context,string)error{
	s.completed=true
	return s.completeErr
}
type fakeActivationUserReader struct{user auth.User;err error}
func (r fakeActivationUserReader) GetUserByID(context.Context,string)(auth.User,error){return r.user,r.err}

func TestCustomerActivationWaitsForAllBlnkWalletsBeforeCompleting(t *testing.T){
	verified:=time.Now().UTC()
	user:=auth.User{ID:"pending-customer",Role:"customer",Status:"pending_activation",PhoneE164:"+967777454765",PhoneVerifiedAt:&verified}
	store:=&fakeCustomerActivationStore{}
	provider:=&fakePhoneProvisioningLedger{fakeProvisioningLedger:&fakeProvisioningLedger{}}
	provisioner:=NewProvisioningService(newFakeProvisioningStore(),provider,"ldg_customer_wallets")
	service:=NewCustomerActivationService(store,fakeActivationUserReader{user:user},provisioner)
	if err:=service.Activate(context.Background(),user.ID);err!=nil{t.Fatal(err)}
	if !store.begun||!store.completed||provider.phoneIdentityCalls!=1||len(provider.balanceCalls)!=3{
		t.Fatalf("activation did not complete after provisioning: store=%+v identities=%d balances=%v",store,provider.phoneIdentityCalls,provider.balanceCalls)
	}
}
func TestCustomerActivationRemainsPendingWhenBlnkOutcomeIsUnknown(t *testing.T){
	verified:=time.Now().UTC()
	user:=auth.User{ID:"pending-customer",Role:"customer",Status:"pending_activation",PhoneE164:"+967777454765",PhoneVerifiedAt:&verified}
	store:=&fakeCustomerActivationStore{}
	provider:=&fakePhoneProvisioningLedger{fakeProvisioningLedger:&fakeProvisioningLedger{failCurrency:"SAR"}}
	provisioner:=NewProvisioningService(newFakeProvisioningStore(),provider,"ldg_customer_wallets")
	service:=NewCustomerActivationService(store,fakeActivationUserReader{user:user},provisioner)
	if err:=service.Activate(context.Background(),user.ID);!errors.Is(err,ErrProvisioningNeedsReview){t.Fatalf("unknown Blnk outcome must require reconciliation: %v",err)}
	if !store.begun||store.completed{t.Fatalf("account must remain pending activation: %+v",store)}
}
func TestCustomerActivationRequiresVerifiedCustomer(t *testing.T){
	store:=&fakeCustomerActivationStore{}
	provisioner:=NewProvisioningService(newFakeProvisioningStore(),&fakeProvisioningLedger{},"ldg_customer_wallets")
	service:=NewCustomerActivationService(store,fakeActivationUserReader{user:auth.User{ID:"user",Role:"customer",Status:"pending_activation"}},provisioner)
	if err:=service.Activate(context.Background(),"user");!errors.Is(err,ErrProvisioningNotAllowed){t.Fatalf("unverified customer must not activate: %v",err)}
}

func TestCustomerActivationDoesNotReprovisionAlreadyActiveMerchant(t *testing.T){
	store:=&fakeCustomerActivationStore{}
	provisioner:=NewProvisioningService(newFakeProvisioningStore(),&fakeProvisioningLedger{},"ldg_customer_wallets")
	service:=NewCustomerActivationService(store,fakeActivationUserReader{user:auth.User{ID:"merchant-1",Role:"merchant",Status:"active"}},provisioner)
	if err:=service.Activate(context.Background(),"merchant-1");err!=nil{t.Fatalf("active merchant KYC approval must not invoke customer activation: %v",err)}
	if store.begun||store.completed{t.Fatalf("existing merchant account must not be transitioned: %+v",store)}
}
