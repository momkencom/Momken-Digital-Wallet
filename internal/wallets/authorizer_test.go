package wallets

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

type fakeRow struct {
	id       string
	currency string
	err      error
}

func (r fakeRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	*(dest[0].(*string)) = r.id
	*(dest[1].(*string)) = r.currency
	return nil
}

type fakeQueryer struct{ owned map[string]string }

func (q fakeQueryer) QueryRow(_ context.Context, _ string, args ...any) pgx.Row {
	id, ok := q.owned[args[0].(string)+":"+args[1].(string)]
	if !ok {
		return fakeRow{err: errors.New("not found")}
	}
	return fakeRow{id: id, currency: "YER"}
}
func TestWalletAuthorizerResolvesOnlyActorOwnedWallets(t *testing.T) {
	a := NewWalletAuthorizer(fakeQueryer{owned: map[string]string{"wallet-a:user-1": "blnk-a", "wallet-b:user-1": "blnk-b"}})
	source, destination, err := a.ResolveBalances(context.Background(), "user-1", "wallet-a", "wallet-b", "YER")
	if err != nil || source != "blnk-a" || destination != "blnk-b" {
		t.Fatalf("unexpected authorization result %q %q %v", source, destination, err)
	}
}
func TestWalletAuthorizerRejectsWalletOwnedByAnotherActor(t *testing.T) {
	a := NewWalletAuthorizer(fakeQueryer{owned: map[string]string{"wallet-a:user-2": "blnk-a", "wallet-b:user-1": "blnk-b"}})
	if _, _, err := a.ResolveBalances(context.Background(), "user-1", "wallet-a", "wallet-b", "YER"); !errors.Is(err, ErrWalletAccessDenied) {
		t.Fatalf("expected access denial, got %v", err)
	}
}
func TestWalletAuthorizerRejectsRequestedCurrencyMismatch(t *testing.T) {
	a := NewWalletAuthorizer(fakeQueryer{owned: map[string]string{"wallet-a:user-1": "blnk-a", "wallet-b:user-1": "blnk-b"}})
	if _, _, err := a.ResolveBalances(context.Background(), "user-1", "wallet-a", "wallet-b", "SAR"); !errors.Is(err, ErrWalletAccessDenied) {
		t.Fatalf("expected currency mismatch denial, got %v", err)
	}
}
