package wallets

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

var (
	ErrProvisioningNotAllowed  = errors.New("wallet provisioning not allowed")
	ErrProvisioningNeedsReview = errors.New("wallet provisioning outcome requires manual reconciliation")
	ErrProvisioningUnavailable = errors.New("wallet provisioning is not configured")
)

var supportedCurrencies = []string{"YER", "SAR", "USD"}

type ProvisioningLedger interface {
	CreateIdentity(userID, email string) (string, error)
	CreateBalance(ledgerID, identityID, currency string) (string, error)
}

type PhoneProvisioningLedger interface {
	CreateIdentityForPhone(userID, phoneE164 string) (string, error)
}

type ProvisioningStore interface {
	IdentityState(context.Context, string) (identityID, state string, err error)
	ClaimIdentity(context.Context, string) (bool, error)
	MarkIdentityReady(context.Context, string, string) error
	MarkIdentityUnknown(context.Context, string) error
	EnsureWallet(context.Context, string, string, string) (Wallet, error)
	ClaimWallet(context.Context, string) (bool, error)
	MarkWalletReady(context.Context, string, string) error
	MarkWalletUnknown(context.Context, string) error
	ListWallets(context.Context, string) ([]Wallet, error)
}

type Wallet struct {
	ID                string `json:"id"`
	Currency          string `json:"currency"`
	Status            string `json:"status"`
	ProvisioningState string `json:"provisioning_state,omitempty"`
	BlnkBalanceID     string `json:"-"`
}

type ProvisioningService struct {
	store    ProvisioningStore
	ledger   ProvisioningLedger
	ledgerID string
}

func NewProvisioningService(store ProvisioningStore, ledger ProvisioningLedger, ledgerID string) *ProvisioningService {
	return &ProvisioningService{store: store, ledger: ledger, ledgerID: ledgerID}
}

func (s *ProvisioningService) Provision(ctx context.Context, user auth.User) ([]Wallet, error) {
	if s == nil || s.store == nil || s.ledger == nil || strings.TrimSpace(s.ledgerID) == "" {
		return nil, ErrProvisioningUnavailable
	}
	if user.ID == "" || user.Email == "" && (user.PhoneE164 == "" || user.PhoneVerifiedAt == nil) || user.Role != "customer" && user.Role != "merchant" || user.Status != "active" && user.Status != "pending_activation" {
		return nil, ErrProvisioningNotAllowed
	}
	identityID, state, err := s.store.IdentityState(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("load Blnk identity state: %w", err)
	}
	if identityID == "" {
		var phoneLedger PhoneProvisioningLedger
		if user.Email == "" {
			var ok bool
			phoneLedger, ok = s.ledger.(PhoneProvisioningLedger)
			if !ok {
				return nil, ErrProvisioningNotAllowed
			}
		}
		if state == "unknown" || state == "creating" {
			return nil, ErrProvisioningNeedsReview
		}
		claimed, err := s.store.ClaimIdentity(ctx, user.ID)
		if err != nil {
			return nil, fmt.Errorf("claim identity provisioning: %w", err)
		}
		if !claimed {
			return nil, ErrProvisioningNeedsReview
		}
		if user.Email != "" {
			identityID, err = s.ledger.CreateIdentity(user.ID, user.Email)
		} else {
			identityID, err = phoneLedger.CreateIdentityForPhone(user.ID, user.PhoneE164)
		}
		if err != nil {
			_ = s.store.MarkIdentityUnknown(ctx, user.ID)
			return nil, ErrProvisioningNeedsReview
		}
		if strings.TrimSpace(identityID) == "" {
			_ = s.store.MarkIdentityUnknown(ctx, user.ID)
			return nil, ErrProvisioningNeedsReview
		}
		if err := s.store.MarkIdentityReady(ctx, user.ID, identityID); err != nil {
			_ = s.store.MarkIdentityUnknown(ctx, user.ID)
			return nil, fmt.Errorf("persist Blnk identity: %w", err)
		}
	} else if state != "ready" {
		return nil, ErrProvisioningNeedsReview
	}

	for _, currency := range supportedCurrencies {
		walletID, err := randomWalletID()
		if err != nil {
			return nil, err
		}
		wallet, err := s.store.EnsureWallet(ctx, user.ID, currency, walletID)
		if err != nil {
			return nil, fmt.Errorf("ensure %s wallet: %w", currency, err)
		}
		if wallet.ProvisioningState == "ready" && wallet.BlnkBalanceID != "" {
			continue
		}
		if wallet.ProvisioningState != "pending" {
			return nil, ErrProvisioningNeedsReview
		}
		claimed, err := s.store.ClaimWallet(ctx, wallet.ID)
		if err != nil {
			return nil, fmt.Errorf("claim %s wallet provisioning: %w", currency, err)
		}
		if !claimed {
			return nil, ErrProvisioningNeedsReview
		}
		balanceID, err := s.ledger.CreateBalance(s.ledgerID, identityID, currency)
		if err != nil || strings.TrimSpace(balanceID) == "" {
			_ = s.store.MarkWalletUnknown(ctx, wallet.ID)
			return nil, ErrProvisioningNeedsReview
		}
		if err := s.store.MarkWalletReady(ctx, wallet.ID, balanceID); err != nil {
			_ = s.store.MarkWalletUnknown(ctx, wallet.ID)
			return nil, fmt.Errorf("persist %s Blnk balance: %w", currency, err)
		}
	}
	wallets, err := s.store.ListWallets(ctx, user.ID)
	if err != nil {
		return nil, fmt.Errorf("list provisioned wallets: %w", err)
	}
	return wallets, nil
}

func (s *ProvisioningService) List(ctx context.Context, user auth.User) ([]Wallet, error) {
	if s == nil || s.store == nil {
		return nil, ErrProvisioningUnavailable
	}
	if user.ID == "" || user.Role != "customer" && user.Role != "merchant" || user.Status != "active" {
		return nil, ErrProvisioningNotAllowed
	}
	return s.store.ListWallets(ctx, user.ID)
}

func randomWalletID() (string, error) {
	buffer := make([]byte, 18)
	if _, err := rand.Read(buffer); err != nil {
		return "", fmt.Errorf("generate wallet ID: %w", err)
	}
	return "wlt_" + base64.RawURLEncoding.EncodeToString(buffer), nil
}
