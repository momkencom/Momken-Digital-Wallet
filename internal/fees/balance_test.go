package fees

import (
	"context"
	"errors"
	"testing"

	blnkgo "github.com/blnkfinance/blnk-go"
)

type fakeBalanceReader struct {
	balance *blnkgo.LedgerBalance
	err     error
}

func (f fakeBalanceReader) GetBalance(string, bool) (*blnkgo.LedgerBalance, error) {
	return f.balance, f.err
}

func TestBlnkBalanceVerifierRequiresExactBalanceCurrencyAndLedger(t *testing.T) {
	base := &blnkgo.LedgerBalance{BalanceID: "bln-fees", Currency: "YER", LedgerID: "customer-ledger"}
	tests := []struct {
		name    string
		balance *blnkgo.LedgerBalance
		err     error
		wantErr bool
	}{
		{"valid", base, nil, false},
		{"wrong id", &blnkgo.LedgerBalance{BalanceID: "other", Currency: "YER", LedgerID: "customer-ledger"}, nil, true},
		{"wrong currency", &blnkgo.LedgerBalance{BalanceID: "bln-fees", Currency: "USD", LedgerID: "customer-ledger"}, nil, true},
		{"wrong ledger", &blnkgo.LedgerBalance{BalanceID: "bln-fees", Currency: "YER", LedgerID: "other-ledger"}, nil, true},
		{"provider unavailable", nil, errors.New("unavailable"), true},
		{"empty response", nil, nil, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			verifier := NewBlnkBalanceVerifier(fakeBalanceReader{balance: tc.balance, err: tc.err}, "customer-ledger")
			err := verifier.VerifyFeeBalance(context.Background(), "bln-fees", "YER")
			if tc.wantErr && !errors.Is(err, ErrBalanceUnverified) {
				t.Fatalf("expected unverified balance error, got %v", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected verification error: %v", err)
			}
		})
	}
}
