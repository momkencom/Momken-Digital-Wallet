package wallets

import (
	"context"
	"time"
)

// AdminWallet is the intentionally limited, read-only wallet view exposed to administrators.
// Internal Blnk balance identifiers and customer secrets are never included.
type AdminWallet struct {
	ID                string    `json:"id"`
	OwnerUserID       string    `json:"user_id"`
	Currency          string    `json:"currency"`
	Status            string    `json:"status"`
	ProvisioningState string    `json:"provisioning_state"`
	CreatedAt         time.Time `json:"created_at"`
	UpdatedAt         time.Time `json:"updated_at"`
}

type AdminWalletListStore interface {
	AdminPermissionChecker
	ListAdminWallets(context.Context, int) ([]AdminWallet, error)
}
