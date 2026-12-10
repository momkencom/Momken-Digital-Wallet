package limits

import (
	"context"
	"errors"
	"testing"
	"time"
)

type fakeStore struct {
	policy                                                                                      Policy
	reserveErr                                                                                  error
	reservedActor, reservedOperationID, reservedOperationType, reservedAmount, reservedCurrency string
	reservedAt                                                                                  time.Time
	approved                                                                                    Policy
	getErr                                                                                      error
}

func (s *fakeStore) CreateDraft(_ context.Context, p Policy) (Policy, error) {
	p.Version = 1
	p.Status = "draft"
	s.policy = p
	return p, nil
}
func (s *fakeStore) List(context.Context, string, string, string) ([]Policy, error) {
	return []Policy{s.policy}, nil
}
func (s *fakeStore) Get(context.Context, string, string, string, int64) (Policy, error) {
	return s.policy, s.getErr
}
func (s *fakeStore) Approve(_ context.Context, _ string, _ string, _ string, _ int64, _ string, _ time.Time) (Policy, error) {
	return s.approved, nil
}
func (s *fakeStore) Reserve(_ context.Context, actor, operationID, operationType, amount, currency string, at time.Time) error {
	s.reservedActor, s.reservedOperationID, s.reservedOperationType, s.reservedAmount, s.reservedCurrency = actor, operationID, operationType, amount, currency
	s.reservedAt = at
	return s.reserveErr
}
func (s *fakeStore) MarkApplied(context.Context, string) error { return nil }
func (s *fakeStore) Release(context.Context, string) error     { return nil }

type fixedClock struct{ at time.Time }

func (c fixedClock) Now() time.Time { return c.at }

func validDraft() DraftRequest {
	return DraftRequest{Currency: "YER", ActorRole: "customer", OperationType: "wallet_transfer", Enabled: true,
		MaxTransactionAmount: "5000", DailyAmountLimit: "10000", DailyTransactionLimit: 5,
		MonthlyAmountLimit: "50000", MonthlyTransactionLimit: 20}
}
func TestCreateDraftValidatesExactCapsAndPeriodRelationships(t *testing.T) {
	store := &fakeStore{}
	service := NewService(store, fixedClock{at: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)})
	if _, err := service.CreateDraft(context.Background(), "admin-1", validDraft()); err != nil {
		t.Fatalf("valid policy rejected: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*DraftRequest)
	}{
		{"zero max transaction", func(p *DraftRequest) { p.MaxTransactionAmount = "0" }},
		{"daily amount below per transaction", func(p *DraftRequest) { p.DailyAmountLimit = "4999" }},
		{"monthly amount below daily", func(p *DraftRequest) { p.MonthlyAmountLimit = "9999" }},
		{"daily count above monthly", func(p *DraftRequest) { p.DailyTransactionLimit = 21 }},
		{"fractional amount", func(p *DraftRequest) { p.MaxTransactionAmount = "1.5" }},
		{"purchase role mismatch", func(p *DraftRequest) { p.ActorRole = "merchant"; p.OperationType = "merchant_purchase" }},
		{"refund role mismatch", func(p *DraftRequest) { p.ActorRole = "customer"; p.OperationType = "merchant_refund" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := validDraft()
			tc.mutate(&p)
			if _, err := service.CreateDraft(context.Background(), "admin-1", p); !errors.Is(err, ErrInvalidPolicy) {
				t.Fatalf("expected invalid policy, got %v", err)
			}
		})
	}
}
func TestReserveValidatesOperationAndUsesUTCClock(t *testing.T) {
	now := time.Date(2026, 12, 10, 21, 42, 0, 0, time.FixedZone("local", 3*60*60))
	store := &fakeStore{}
	service := NewService(store, fixedClock{at: now})
	if err := service.Reserve(context.Background(), "customer-1", "purchase-1", "merchant_purchase", "12345", "YER"); err != nil {
		t.Fatal(err)
	}
	if store.reservedActor != "customer-1" || store.reservedOperationID != "purchase-1" || store.reservedOperationType != "merchant_purchase" || store.reservedAmount != "12345" || store.reservedCurrency != "YER" || !store.reservedAt.Equal(now.UTC()) {
		t.Fatalf("wrong limit reservation input: %+v", store)
	}
	if err := service.Reserve(context.Background(), "customer-1", "purchase-2", "merchant_purchase", "0", "YER"); !errors.Is(err, ErrInvalidReservation) {
		t.Fatalf("zero amount must be rejected: %v", err)
	}
	if err := service.Reserve(context.Background(), "customer-1", "transfer-1", "unknown_operation", "100", "YER"); !errors.Is(err, ErrInvalidReservation) {
		t.Fatalf("unknown operation must be rejected: %v", err)
	}
}
func TestApproveRequiresIndependentMakerChecker(t *testing.T) {
	store := &fakeStore{policy: Policy{Status: "draft", CreatedBy: "admin-1"}, approved: Policy{Status: "approved", ApprovedBy: "admin-2"}}
	service := NewService(store, fixedClock{at: time.Now().UTC()})
	if _, err := service.Approve(context.Background(), "admin-1", "YER", "customer", "wallet_transfer", 1); !errors.Is(err, ErrSelfApproval) {
		t.Fatalf("maker self approval must fail: %v", err)
	}
	got, err := service.Approve(context.Background(), "admin-2", "YER", "customer", "wallet_transfer", 1)
	if err != nil || got.Status != "approved" || got.ApprovedBy != "admin-2" {
		t.Fatalf("independent approval failed: %+v err=%v", got, err)
	}
}

func TestCreateDraftAllowsDisabledPolicyForExplicitOperationFreeze(t *testing.T) {
	store := &fakeStore{}
	service := NewService(store, fixedClock{at: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC)})
	request := validDraft()
	request.Enabled = false
	got, err := service.CreateDraft(context.Background(), "admin-1", request)
	if err != nil {
		t.Fatalf("disabled policy draft should be configurable to freeze an operation: %v", err)
	}
	if got.Enabled || got.Status != "draft" {
		t.Fatalf("disabled policy draft was not preserved: %+v", got)
	}
}
