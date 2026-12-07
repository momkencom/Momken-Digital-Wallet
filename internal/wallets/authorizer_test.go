package wallets

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/recipients"
	"github.com/jackc/pgx/v5"
)

type fakeRow struct {
	id, currency string
	err          error
}

func (r fakeRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	*(dest[0].(*string)) = r.id
	if len(dest) > 1 {
		*(dest[1].(*string)) = r.currency
	}
	return nil
}

type fakeQueryer struct{ rows map[string]fakeRow }

func (q fakeQueryer) QueryRow(_ context.Context, _ string, args ...any) pgx.Row {
	key := args[0].(string) + ":" + args[1].(string)
	if row, ok := q.rows[key]; ok {
		return row
	}
	return fakeRow{err: errors.New("not found")}
}
func TestWalletAuthorizerAllowsActiveCrossCustomerRecipient(t *testing.T) {
	a := NewWalletAuthorizer(fakeQueryer{rows: map[string]fakeRow{
		"wallet-a:user-1": {id: "blnk-a", currency: "YER"},
		"wallet-b:YER":    {id: "blnk-b", currency: "YER"},
	}})
	source, destination, err := a.ResolveBalances(context.Background(), "user-1", "wallet-a", "wallet-b", "YER")
	if err != nil || source != "blnk-a" || destination != "blnk-b" {
		t.Fatalf("unexpected authorization result %q %q %v", source, destination, err)
	}
}
func TestWalletAuthorizerRejectsSourceWalletOwnedByAnotherActor(t *testing.T) {
	a := NewWalletAuthorizer(fakeQueryer{rows: map[string]fakeRow{
		"wallet-a:user-2": {id: "blnk-a", currency: "YER"}, "wallet-b:YER": {id: "blnk-b", currency: "YER"},
	}})
	if _, _, err := a.ResolveBalances(context.Background(), "user-1", "wallet-a", "wallet-b", "YER"); !errors.Is(err, ErrWalletAccessDenied) {
		t.Fatalf("expected access denial, got %v", err)
	}
}
func TestWalletAuthorizerRejectsDestinationCurrencyMismatch(t *testing.T) {
	a := NewWalletAuthorizer(fakeQueryer{rows: map[string]fakeRow{
		"wallet-a:user-1": {id: "blnk-a", currency: "YER"}, "wallet-b:SAR": {id: "blnk-b", currency: "SAR"},
	}})
	if _, _, err := a.ResolveBalances(context.Background(), "user-1", "wallet-a", "wallet-b", "YER"); !errors.Is(err, ErrWalletAccessDenied) {
		t.Fatalf("expected currency mismatch denial, got %v", err)
	}
}
func TestRecipientResolverUsesNormalizedVerifiedMobile(t *testing.T) {
	a := NewWalletAuthorizer(fakeQueryer{rows: map[string]fakeRow{"+967712345678:YER": {id: "wallet-recipient"}}})
	id, err := recipients.NormalizeIdentifier("712345678")
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.ResolveRecipientWallet(context.Background(), id, "YER")
	if err != nil || got != "wallet-recipient" {
		t.Fatalf("unexpected recipient resolution %q %v", got, err)
	}
}
func TestRecipientResolverSupportsTenDigitAlternateNumber(t *testing.T) {
	a := NewWalletAuthorizer(fakeQueryer{rows: map[string]fakeRow{"1234567890:YER": {id: "wallet-alias"}}})
	id, err := recipients.NormalizeIdentifier("1234567890")
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.ResolveRecipientWallet(context.Background(), id, "YER")
	if err != nil || got != "wallet-alias" {
		t.Fatalf("unexpected alternate number resolution %q %v", got, err)
	}
}

func TestRecipientResolverSupportsAccountNumber(t *testing.T) {
	a := NewWalletAuthorizer(fakeQueryer{rows: map[string]fakeRow{"123456789012:YER": {id: "wallet-recipient"}}})
	id, err := recipients.NormalizeIdentifier("1234-5678-9012")
	if err != nil {
		t.Fatal(err)
	}
	got, err := a.ResolveRecipientWallet(context.Background(), id, "YER")
	if err != nil || got != "wallet-recipient" {
		t.Fatalf("unexpected recipient resolution %q %v", got, err)
	}
}

type queryCapture struct {
	query string
	row   pgx.Row
}

func (q *queryCapture) QueryRow(_ context.Context, query string, _ ...any) pgx.Row {
	q.query = query
	return q.row
}

func TestMobileRecipientLookupRequiresVerifiedPhoneAndReadyWallet(t *testing.T) {
	q := &queryCapture{row: fakeRow{id: "wallet-verified"}}
	a := NewWalletAuthorizer(q)
	_, err := a.ResolveRecipientWallet(context.Background(), recipients.Identifier{Type: recipients.IdentifierMobile, Value: "+967712345678"}, "YER")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(q.query, "phone_verified_at IS NOT NULL") || !strings.Contains(q.query, "provisioning_state='ready'") {
		t.Fatalf("recipient lookup must require a verified phone and provisioned wallet: %s", q.query)
	}
}

type fakeRecipientDetailsRow struct {
	name, account, currency string
	err                     error
}

func (r fakeRecipientDetailsRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	*(dest[0].(*string)) = r.name
	*(dest[1].(*string)) = r.account
	*(dest[2].(*string)) = r.currency
	return nil
}

type querySequenceCapture struct {
	queries []string
	args    [][]any
	rows    []pgx.Row
}

func (q *querySequenceCapture) QueryRow(_ context.Context, query string, args ...any) pgx.Row {
	q.queries = append(q.queries, query)
	q.args = append(q.args, args)
	row := q.rows[0]
	q.rows = q.rows[1:]
	return row
}

func TestRecipientLookupExcludesSelfRequiresVerifiedPhoneAndRateLimits(t *testing.T) {
	q := &querySequenceCapture{rows: []pgx.Row{
		fakeRow{id: "attempt-1"},
		fakeRecipientDetailsRow{name: "Recipient Name", account: "123456789012", currency: "YER"},
	}}
	a := NewWalletAuthorizer(q)
	details, err := a.LookupRecipient(context.Background(), "sender-user", recipients.Identifier{Type: recipients.IdentifierMobile, Value: "+967712345678"}, "YER")
	if err != nil {
		t.Fatal(err)
	}
	if details.DisplayName != "Recipient Name" || details.AccountNumber != "123456789012" || details.Currency != "YER" {
		t.Fatalf("unexpected details: %+v", details)
	}
	if len(q.queries) != 2 || !strings.Contains(q.queries[0], "pg_advisory_xact_lock") || !strings.Contains(q.queries[0], "interval '1 minute'") || !strings.Contains(q.queries[0], "interval '24 hours'") {
		t.Fatalf("recipient lookup must use serialized per-customer rate limiting: %+v", q.queries)
	}
	lookupSQL := q.queries[1]
	for _, required := range []string{"phone_verified_at IS NOT NULL", "u.id<>$3", "provisioning_state='ready'", "u.status='active'", "u.role='customer'"} {
		if !strings.Contains(lookupSQL, required) {
			t.Fatalf("lookup query missing %q: %s", required, lookupSQL)
		}
	}
	if q.args[1][2] != "sender-user" {
		t.Fatalf("actor must be excluded from recipient lookup: %#v", q.args[1])
	}
}

func TestAlternateNumberLookupUsesImmutableAliasColumn(t *testing.T) {
	q := &querySequenceCapture{rows: []pgx.Row{fakeRow{id: "attempt-1"}, fakeRecipientDetailsRow{name: "Alias Recipient", account: "123456789012", currency: "YER"}}}
	_, err := NewWalletAuthorizer(q).LookupRecipient(context.Background(), "sender", recipients.Identifier{Type: recipients.IdentifierAlias, Value: "1234567890"}, "YER")
	if err != nil {
		t.Fatal(err)
	}
	if len(q.queries) != 2 || !strings.Contains(q.queries[1], "u.alternate_number=$1") {
		t.Fatalf("expected alias lookup predicate, got %+v", q.queries)
	}
}

func TestRecipientLookupMapsMissingRecipientAndRateLimit(t *testing.T) {
	missing := &querySequenceCapture{rows: []pgx.Row{fakeRow{id: "attempt-1"}, fakeRecipientDetailsRow{err: pgx.ErrNoRows}}}
	if _, err := NewWalletAuthorizer(missing).LookupRecipient(context.Background(), "sender", recipients.Identifier{Type: recipients.IdentifierAccount, Value: "123456789012"}, "YER"); !errors.Is(err, recipients.ErrRecipientNotFound) {
		t.Fatalf("expected not found, got %v", err)
	}
	limited := &querySequenceCapture{rows: []pgx.Row{fakeRow{err: pgx.ErrNoRows}}}
	if _, err := NewWalletAuthorizer(limited).LookupRecipient(context.Background(), "sender", recipients.Identifier{Type: recipients.IdentifierAccount, Value: "123456789012"}, "YER"); !errors.Is(err, recipients.ErrLookupRateLimited) {
		t.Fatalf("expected rate limit, got %v", err)
	}
}
