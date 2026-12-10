package fees

import (
	"context"
	"strings"

	blnkgo "github.com/blnkfinance/blnk-go"
)

type BalanceReader interface {
	GetBalance(string, bool) (*blnkgo.LedgerBalance, error)
}

type BlnkBalanceVerifier struct {
	reader   BalanceReader
	ledgerID string
}

func NewBlnkBalanceVerifier(reader BalanceReader, ledgerID string) *BlnkBalanceVerifier {
	return &BlnkBalanceVerifier{reader: reader, ledgerID: ledgerID}
}

func (v *BlnkBalanceVerifier) VerifyFeeBalance(ctx context.Context, balanceID, currency string) error {
	if v == nil || v.reader == nil || strings.TrimSpace(v.ledgerID) == "" ||
		balanceID == "" || balanceID != strings.TrimSpace(balanceID) ||
		(currency != "YER" && currency != "SAR" && currency != "USD") || ctx.Err() != nil {
		return ErrBalanceUnverified
	}
	balance, err := v.reader.GetBalance(balanceID, false)
	if err != nil || balance == nil || balance.BalanceID != balanceID ||
		balance.Currency != currency || balance.LedgerID != v.ledgerID {
		return ErrBalanceUnverified
	}
	if ctx.Err() != nil {
		return ErrBalanceUnverified
	}
	return nil
}
