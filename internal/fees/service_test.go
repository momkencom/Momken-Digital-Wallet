package fees

import (
	"context"
	"errors"
	"testing"
	"time"
)

type memoryPolicyStore struct {
	rows []Policy
}

func (m *memoryPolicyStore) CreateDraft(_ context.Context, p Policy) (Policy, error) {
	for _, row := range m.rows {
		if row.Currency == p.Currency && row.Version >= p.Version {
			p.Version = row.Version + 1
		}
	}
	if p.Version == 0 {
		p.Version = 1
	}
	m.rows = append(m.rows, p)
	return p, nil
}
func (m *memoryPolicyStore) List(_ context.Context, currency string) ([]Policy, error) {
	out := []Policy{}
	for _, row := range m.rows {
		if currency == "" || row.Currency == currency {
			out = append(out, row)
		}
	}
	return out, nil
}
func (m *memoryPolicyStore) Get(_ context.Context, currency string, version int64) (Policy, error) {
	for _, row := range m.rows {
		if row.Currency == currency && row.Version == version {
			return row, nil
		}
	}
	return Policy{}, ErrNotFound
}
func (m *memoryPolicyStore) Approve(_ context.Context, currency string, version int64, actor string, at time.Time) (Policy, error) {
	for i := range m.rows {
		p := &m.rows[i]
		if p.Currency != currency || p.Version != version {
			continue
		}
		if p.Status != "draft" {
			return Policy{}, ErrNotDraft
		}
		if p.CreatedBy == actor {
			return Policy{}, ErrSelfApproval
		}
		for j := range m.rows {
			if m.rows[j].Currency == currency && m.rows[j].Status == "approved" {
				m.rows[j].Status = "retired"
				m.rows[j].EffectiveTo = &at
			}
		}
		p.Status, p.ApprovedBy, p.ApprovedAt, p.EffectiveFrom = "approved", actor, &at, &at
		return *p, nil
	}
	return Policy{}, ErrNotFound
}
func (m *memoryPolicyStore) ActivePolicy(_ context.Context, currency string, _ time.Time) (Policy, bool, error) {
	for i := len(m.rows) - 1; i >= 0; i-- {
		if m.rows[i].Currency == currency && m.rows[i].Status == "approved" {
			return m.rows[i], true, nil
		}
	}
	return Policy{Currency: currency, Enabled: false}, false, nil
}

type feeVerifierFake struct {
	id, currency string
	err          error
	calls        int
}

func (f *feeVerifierFake) VerifyFeeBalance(_ context.Context, id, currency string) error {
	f.calls++
	if f.err != nil {
		return f.err
	}
	if id != f.id || currency != f.currency {
		return ErrBalanceUnverified
	}
	return nil
}

type feeClock struct{ at time.Time }

func (c feeClock) Now() time.Time { return c.at }

func TestFeePolicyRequiresMakerCheckerAndVerifiesPlatformBalance(t *testing.T) {
	store := &memoryPolicyStore{}
	verifier := &feeVerifierFake{id: "bln-fees-yer", currency: "YER"}
	clock := feeClock{at: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)}
	service := NewService(store, verifier, clock)
	draft, err := service.CreateDraft(context.Background(), "maker", DraftRequest{
		Currency: "YER", Enabled: true, RateBPS: 250,
		FixedAmount: "0", MinAmount: "1", MaxAmount: "0",
		RoundingMode: RoundingFloor, PlatformBalanceID: "bln-fees-yer",
	})
	if err != nil || draft.Status != "draft" || draft.Version != 1 {
		t.Fatalf("expected versioned draft: %+v err=%v", draft, err)
	}
	if _, err := service.ActivePolicy(context.Background(), "YER"); err != nil {
		t.Fatal(err)
	} else if active, _ := service.ActivePolicy(context.Background(), "YER"); active.Enabled {
		t.Fatal("draft fee policy must not become active")
	}
	if _, err := service.Approve(context.Background(), "maker", "YER", draft.Version); !errors.Is(err, ErrSelfApproval) {
		t.Fatalf("maker must not approve own fee policy: %v", err)
	}
	approved, err := service.Approve(context.Background(), "checker", "YER", draft.Version)
	if err != nil || approved.Status != "approved" || approved.ApprovedBy != "checker" || verifier.calls != 1 {
		t.Fatalf("checker approval must verify the platform balance: %+v err=%v calls=%d", approved, err, verifier.calls)
	}
	active, err := service.ActivePolicy(context.Background(), "YER")
	if err != nil || !active.Enabled || active.PlatformBalanceID != "bln-fees-yer" {
		t.Fatalf("approved policy must be active: %+v err=%v", active, err)
	}
}

func TestEnabledFeePolicyCannotBeApprovedWithoutVerifiedPlatformBalance(t *testing.T) {
	store := &memoryPolicyStore{}
	service := NewService(store, nil, nil)
	draft, err := service.CreateDraft(context.Background(), "maker", DraftRequest{
		Currency: "SAR", Enabled: true, RateBPS: 100,
		FixedAmount: "0", MinAmount: "1", MaxAmount: "0",
		RoundingMode: RoundingFloor, PlatformBalanceID: "bln-fees-sar",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.Approve(context.Background(), "checker", "SAR", draft.Version); !errors.Is(err, ErrBalanceUnverified) {
		t.Fatalf("approval must fail closed without a balance verifier: %v", err)
	}
}

func TestFeePolicyDraftRejectsInvalidValues(t *testing.T) {
	service := NewService(&memoryPolicyStore{}, &feeVerifierFake{}, nil)
	invalid := []DraftRequest{
		{Currency: "EUR", Enabled: true, RateBPS: 1, FixedAmount: "0", MinAmount: "0", MaxAmount: "0", RoundingMode: RoundingFloor, PlatformBalanceID: "x"},
		{Currency: "YER", Enabled: true, RateBPS: 10001, FixedAmount: "0", MinAmount: "0", MaxAmount: "0", RoundingMode: RoundingFloor, PlatformBalanceID: "x"},
		{Currency: "YER", Enabled: true, RateBPS: 100, FixedAmount: "-1", MinAmount: "0", MaxAmount: "0", RoundingMode: RoundingFloor, PlatformBalanceID: "x"},
		{Currency: "YER", Enabled: true, RateBPS: 100, FixedAmount: "0", MinAmount: "100", MaxAmount: "10", RoundingMode: RoundingFloor, PlatformBalanceID: "x"},
		{Currency: "YER", Enabled: true, RateBPS: 100, FixedAmount: "0", MinAmount: "0", MaxAmount: "0", RoundingMode: "half_even", PlatformBalanceID: "x"},
		{Currency: "YER", Enabled: true, RateBPS: 100, FixedAmount: "0", MinAmount: "0", MaxAmount: "0", RoundingMode: RoundingFloor},
	}
	for _, input := range invalid {
		if _, err := service.CreateDraft(context.Background(), "maker", input); !errors.Is(err, ErrInvalidFeePolicy) {
			t.Fatalf("invalid fee policy accepted: %+v err=%v", input, err)
		}
	}
}

func TestFeePolicyVersionsRetirePreviousApprovedPolicy(t *testing.T) {
	store := &memoryPolicyStore{}
	verifier := &feeVerifierFake{id: "bln-fees", currency: "USD"}
	service := NewService(store, verifier, feeClock{at: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)})
	create := func(maker string, bps int64) Policy {
		p, err := service.CreateDraft(context.Background(), maker, DraftRequest{
			Currency: "USD", Enabled: true, RateBPS: bps, FixedAmount: "0",
			MinAmount: "1", MaxAmount: "0", RoundingMode: RoundingFloor, PlatformBalanceID: "bln-fees",
		})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	first := create("maker-1", 100)
	if _, err := service.Approve(context.Background(), "checker-1", "USD", first.Version); err != nil {
		t.Fatal(err)
	}
	second := create("maker-2", 200)
	if _, err := service.Approve(context.Background(), "checker-2", "USD", second.Version); err != nil {
		t.Fatal(err)
	}
	if store.rows[0].Status != "retired" || store.rows[1].Status != "approved" {
		t.Fatalf("new policy must retire old version: %+v", store.rows)
	}
}
