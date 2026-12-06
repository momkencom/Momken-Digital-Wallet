package wallets

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"
)

var ErrWalletAccessDenied = errors.New("wallet access denied")

type queryRower interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}
type WalletAuthorizer struct{ db queryRower }

func NewWalletAuthorizer(db queryRower) *WalletAuthorizer { return &WalletAuthorizer{db: db} }

func (a *WalletAuthorizer) ResolveBalances(ctx context.Context, actorID, sourceWalletID, destinationWalletID, requestedCurrency string) (string, string, error) {
	if a == nil || a.db == nil || strings.TrimSpace(actorID) == "" {
		return "", "", ErrWalletAccessDenied
	}
	source, sourceCurrency, err := a.resolve(ctx, actorID, sourceWalletID)
	if err != nil {
		return "", "", ErrWalletAccessDenied
	}
	destination, destinationCurrency, err := a.resolve(ctx, actorID, destinationWalletID)
	if err != nil {
		return "", "", ErrWalletAccessDenied
	}
	if source == destination || sourceCurrency != destinationCurrency || sourceCurrency != requestedCurrency {
		return "", "", ErrWalletAccessDenied
	}
	return source, destination, nil
}
func (a *WalletAuthorizer) resolve(ctx context.Context, actorID, walletID string) (string, string, error) {
	var balanceID, currency string
	err := a.db.QueryRow(ctx, `SELECT blnk_balance_id,currency FROM wallets WHERE id=$1 AND owner_user_id=$2 AND status='active'`, walletID, actorID).Scan(&balanceID, &currency)
	if err != nil || strings.TrimSpace(balanceID) == "" {
		return "", "", ErrWalletAccessDenied
	}
	return balanceID, currency, nil
}
