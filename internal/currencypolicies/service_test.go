package currencypolicies

import (
	"context"
	"errors"
	"math/big"
	"testing"
	"time"
)

type memoryStore struct {
	rows   []Policy
	active map[string]Policy
}

func (m *memoryStore) CreateDraft(_ context.Context, p Policy) (Policy, error) {
	for _, r := range m.rows {
		if r.Currency == p.Currency && r.Version >= p.Version {
			p.Version = r.Version + 1
		}
	}
	if p.Version == 0 {
		p.Version = 2
	} // version 1 is the migration's unowned placeholder draft
	m.rows = append(m.rows, p)
	return p, nil
}
func (m *memoryStore) List(_ context.Context, currency string) ([]Policy, error) {
	out := []Policy{}
	for _, r := range m.rows {
		if currency == "" || r.Currency == currency {
			out = append(out, r)
		}
	}
	return out, nil
}
func (m *memoryStore) Approve(_ context.Context, currency string, version int64, actor string, at time.Time) (Policy, error) {
	for i := range m.rows {
		p := &m.rows[i]
		if p.Currency == currency && p.Version == version {
			if p.Status != "draft" {
				return Policy{}, ErrNotDraft
			}
			if p.CreatedBy == actor {
				return Policy{}, ErrSelfApproval
			}
			if m.active == nil {
				m.active = map[string]Policy{}
			}
			if old, ok := m.active[currency]; ok {
				old.Status = "retired"
				old.EffectiveTo = &at
				m.active[currency] = old
				for j := range m.rows {
					if m.rows[j].Currency == currency && m.rows[j].Version == old.Version {
						m.rows[j] = old
					}
				}
			}
			p.Status = "approved"
			p.ApprovedBy = actor
			p.ApprovedAt = &at
			p.EffectiveFrom = &at
			m.active[currency] = *p
			return *p, nil
		}
	}
	return Policy{}, ErrNotFound
}

type fakeClock struct{ now time.Time }

func (c fakeClock) Now() time.Time { return c.now }
func setup() (*Service, *memoryStore) {
	m := &memoryStore{}
	return NewService(m, fakeClock{time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)}), m
}
func validDraft() DraftRequest {
	return DraftRequest{Currency: "YER", Precision: 2, MinAmount: "1", MaxAmount: "999999", RoundingMode: "reject"}
}
func TestCreateDraftDoesNotAssumeOrApprovePolicy(t *testing.T) {
	s, m := setup()
	got, err := s.CreateDraft(context.Background(), "admin-maker", validDraft())
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "draft" || got.ApprovedBy != "" || got.Precision != 2 || len(m.rows) != 1 {
		t.Fatalf("unexpected draft: %+v", got)
	}
}
func TestCreateDraftRejectsUnknownCurrencyAndInvalidBounds(t *testing.T) {
	s, _ := setup()
	for _, d := range []DraftRequest{{Currency: "EUR", Precision: 2, MinAmount: "1", MaxAmount: "2", RoundingMode: "reject"}, {Currency: "YER", Precision: 0, MinAmount: "1", MaxAmount: "2", RoundingMode: "reject"}, {Currency: "YER", Precision: 2, MinAmount: "2", MaxAmount: "1", RoundingMode: "reject"}, {Currency: "YER", Precision: 2, MinAmount: "1.2", MaxAmount: "3", RoundingMode: "reject"}, {Currency: "YER", Precision: 2, MinAmount: "1", MaxAmount: "3", RoundingMode: "round"}} {
		if _, err := s.CreateDraft(context.Background(), "admin", d); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected invalid draft for %+v, got %v", d, err)
		}
	}
}
func TestApprovalRequiresDifferentAdministrator(t *testing.T) {
	s, _ := setup()
	p, err := s.CreateDraft(context.Background(), "admin-maker", validDraft())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Approve(context.Background(), "admin-maker", p.Currency, p.Version); !errors.Is(err, ErrSelfApproval) {
		t.Fatalf("expected maker-checker rejection, got %v", err)
	}
	approved, err := s.Approve(context.Background(), "admin-checker", p.Currency, p.Version)
	if err != nil {
		t.Fatal(err)
	}
	if approved.Status != "approved" || approved.ApprovedBy != "admin-checker" || approved.EffectiveFrom == nil {
		t.Fatalf("unexpected approval: %+v", approved)
	}
}
func TestApprovalCannotBeRepeatedOrApproveMissingDraft(t *testing.T) {
	s, _ := setup()
	p, _ := s.CreateDraft(context.Background(), "maker", validDraft())
	if _, err := s.Approve(context.Background(), "checker", p.Currency, p.Version); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Approve(context.Background(), "other", p.Currency, p.Version); !errors.Is(err, ErrNotDraft) {
		t.Fatalf("expected already approved rejection, got %v", err)
	}
	if _, err := s.Approve(context.Background(), "other", "USD", 99); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected missing policy, got %v", err)
	}
}
func TestDraftAmountsMustBeExactIntegersWithinDatabasePrecision(t *testing.T) {
	s, _ := setup()
	d := validDraft()
	d.MaxAmount = new(big.Int).Exp(big.NewInt(10), big.NewInt(79), nil).String()
	if _, err := s.CreateDraft(context.Background(), "admin", d); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected 78 digit cap, got %v", err)
	}
}

func TestApprovingNewVersionRetiresPreviousPolicy(t *testing.T) {
	s, m := setup()
	first, err := s.CreateDraft(context.Background(), "maker-1", validDraft())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Approve(context.Background(), "checker-1", first.Currency, first.Version); err != nil {
		t.Fatal(err)
	}
	second, err := s.CreateDraft(context.Background(), "maker-2", validDraft())
	if err != nil {
		t.Fatal(err)
	}
	if second.Version <= first.Version {
		t.Fatalf("version did not increase: first=%d second=%d", first.Version, second.Version)
	}
	if _, err = s.Approve(context.Background(), "checker-2", second.Currency, second.Version); err != nil {
		t.Fatal(err)
	}
	rows, _ := m.List(context.Background(), "YER")
	var retired, approved int
	for _, p := range rows {
		if p.Version == first.Version && p.Status == "retired" && p.EffectiveTo != nil {
			retired++
		}
		if p.Version == second.Version && p.Status == "approved" {
			approved++
		}
	}
	if retired != 1 || approved != 1 {
		t.Fatalf("previous policy was not atomically superseded: %+v", rows)
	}
}
