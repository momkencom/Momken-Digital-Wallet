package wallets

import (
	"context"
	"errors"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type CustomerActivationStore interface {
	BeginCustomerActivation(context.Context, string) error
	CompleteCustomerActivation(context.Context, string) error
}

type CustomerActivationUserReader interface {
	GetUserByID(context.Context, string) (auth.User, error)
}

type CustomerActivationService struct {
	store       CustomerActivationStore
	users       CustomerActivationUserReader
	provisioner *ProvisioningService
}

func NewCustomerActivationService(store CustomerActivationStore, users CustomerActivationUserReader, provisioner *ProvisioningService) *CustomerActivationService {
	return &CustomerActivationService{store:store,users:users,provisioner:provisioner}
}

func (s *CustomerActivationService) Activate(ctx context.Context, userID string) error {
	if s==nil || s.store==nil || s.users==nil || s.provisioner==nil || userID=="" {
		return ErrProvisioningUnavailable
	}
	user,err:=s.users.GetUserByID(ctx,userID)
	if err!=nil{return err}
	if user.Status=="active" {
		return nil
	}
	if user.Role!="customer" || user.PhoneVerifiedAt==nil || (user.Status!="pending_verification" && user.Status!="pending_activation") {
		return ErrProvisioningNotAllowed
	}
	if err:=s.store.BeginCustomerActivation(ctx,userID);err!=nil{return err}
	user,err=s.users.GetUserByID(ctx,userID)
	if err!=nil{return err}
	if user.Role!="customer" || user.PhoneVerifiedAt==nil || user.Status!="pending_activation" {
		return ErrProvisioningNotAllowed
	}
	if _,err=s.provisioner.Provision(ctx,user);err!=nil {
		return err
	}
	if err=s.store.CompleteCustomerActivation(ctx,userID);err!=nil {
		return errors.Join(ErrProvisioningNeedsReview,err)
	}
	return nil
}
