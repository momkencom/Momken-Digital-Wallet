package wallets

import (
	"context"
	"errors"
	"strings"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/recipients"
	"github.com/jackc/pgx/v5"
)

var ErrWalletAccessDenied = errors.New("wallet access denied")

type queryRower interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}
type WalletAuthorizer struct{ db queryRower }

func NewWalletAuthorizer(db queryRower) *WalletAuthorizer { return &WalletAuthorizer{db: db} }

func (a *WalletAuthorizer) ResolveBalances(ctx context.Context, actorID, sourceWalletID, destinationWalletID, requestedCurrency string) (string, string, error) {
	if a == nil || a.db == nil || strings.TrimSpace(actorID) == "" || strings.TrimSpace(sourceWalletID) == "" || strings.TrimSpace(destinationWalletID) == "" || sourceWalletID == destinationWalletID {
		return "", "", ErrWalletAccessDenied
	}
	source, sourceCurrency, err := a.resolveSource(ctx, actorID, sourceWalletID)
	if err != nil {
		return "", "", ErrWalletAccessDenied
	}
	destination, destinationCurrency, err := a.resolveDestination(ctx, destinationWalletID, requestedCurrency)
	if err != nil {
		return "", "", ErrWalletAccessDenied
	}
	if source == destination || sourceCurrency != destinationCurrency || sourceCurrency != requestedCurrency {
		return "", "", ErrWalletAccessDenied
	}
	return source, destination, nil
}

func (a *WalletAuthorizer) ResolveRecipientWallet(ctx context.Context, identifier recipients.Identifier, currency string) (string, error) {
	if a == nil || a.db == nil || (currency != "YER" && currency != "SAR" && currency != "USD") {
		return "", ErrWalletAccessDenied
	}
	var query string
	switch identifier.Type {
	case recipients.IdentifierMobile:
		query = `SELECT w.id FROM wallets w JOIN wallet_users u ON u.id=w.owner_user_id
			WHERE u.phone_e164=$1 AND u.phone_verified_at IS NOT NULL AND u.status='active' AND u.role='customer'
			AND w.currency=$2 AND w.status='active' AND w.provisioning_state='ready' AND w.blnk_balance_id IS NOT NULL`
	case recipients.IdentifierAccount:
		query = `SELECT w.id FROM wallets w JOIN wallet_users u ON u.id=w.owner_user_id
			WHERE u.account_number=$1 AND u.status='active' AND u.role='customer' AND w.currency=$2
			AND w.status='active' AND w.provisioning_state='ready' AND w.blnk_balance_id IS NOT NULL`
	case recipients.IdentifierWallet:
		query = `SELECT w.id FROM wallets w JOIN wallet_users u ON u.id=w.owner_user_id
			WHERE w.id=$1 AND u.status='active' AND u.role='customer' AND w.currency=$2
			AND w.status='active' AND w.provisioning_state='ready' AND w.blnk_balance_id IS NOT NULL`
	default:
		return "", ErrWalletAccessDenied
	}
	var walletID string
	if err := a.db.QueryRow(ctx, query, identifier.Value, currency).Scan(&walletID); err != nil || strings.TrimSpace(walletID) == "" {
		return "", ErrWalletAccessDenied
	}
	return walletID, nil
}

func (a *WalletAuthorizer) resolveSource(ctx context.Context, actorID, walletID string) (string, string, error) {
	var balanceID, currency string
	err := a.db.QueryRow(ctx, `SELECT w.blnk_balance_id,w.currency FROM wallets w
		JOIN wallet_users u ON u.id=w.owner_user_id
		WHERE w.id=$1 AND w.owner_user_id=$2 AND u.role='customer' AND u.status='active'
		AND w.status='active' AND w.provisioning_state='ready' AND w.blnk_balance_id IS NOT NULL`, walletID, actorID).Scan(&balanceID, &currency)
	if err != nil || strings.TrimSpace(balanceID) == "" {
		return "", "", ErrWalletAccessDenied
	}
	return balanceID, currency, nil
}

func (a *WalletAuthorizer) resolveDestination(ctx context.Context, walletID, currency string) (string, string, error) {
	var balanceID, actualCurrency string
	err := a.db.QueryRow(ctx, `SELECT w.blnk_balance_id,w.currency FROM wallets w
		JOIN wallet_users u ON u.id=w.owner_user_id
		WHERE w.id=$1 AND w.currency=$2 AND w.status='active' AND w.provisioning_state='ready'
		AND w.blnk_balance_id IS NOT NULL AND u.status='active' AND u.role='customer'`, walletID, currency).Scan(&balanceID, &actualCurrency)
	if err != nil || strings.TrimSpace(balanceID) == "" {
		return "", "", ErrWalletAccessDenied
	}
	return balanceID, actualCurrency, nil
}
