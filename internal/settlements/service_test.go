package settlements

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeStore struct {
	batch       Batch
	items       []Item
	createCalls int
	approveErr  error
	cancelErr   error
}

func (s *fakeStore) CreateBatch(_ context.Context, in CreateRequest) (Batch, bool, error) {
	s.createCalls++
	return Batch{ID: "batch-1", MerchantUserID: in.MerchantUserID, Currency: in.Currency, CutoffAt: in.CutoffAt, Status: "draft", CreatedBy: in.ActorID}, true, nil
}
func (s *fakeStore) GetBatch(context.Context, string) (Batch, []Item, error) {
	return s.batch, s.items, nil
}
func (s *fakeStore) ListBatches(context.Context, ListFilter) ([]Batch, error) {
	return []Batch{s.batch}, nil
}
func (s *fakeStore) ApproveBatch(_ context.Context, id, checker string) (Batch, error) {
	if s.approveErr != nil {
		return Batch{}, s.approveErr
	}
	return Batch{ID: id, Status: "approved", ApprovedBy: checker}, nil
}
func (s *fakeStore) CancelBatch(_ context.Context, id, actor string) (Batch, error) {
	if s.cancelErr != nil {
		return Batch{}, s.cancelErr
	}
	return Batch{ID: id, Status: "cancelled"}, nil
}

type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time { return c.now }

func TestSettlementServiceValidatesCutoffAndIdempotency(t *testing.T) {
	store := &fakeStore{}
	now := time.Date(2026, 12, 10, 20, 0, 0, 0, time.UTC)
	service := NewService(store, fixedClock{now: now})
	request := CreateRequest{ActorID: "admin-1", MerchantUserID: "merchant-1", Currency: "YER", CutoffAt: now.Add(-time.Minute), IdempotencyKey: "settle-1"}
	got, err := service.CreateBatch(context.Background(), request)
	if err != nil || got.ID != "batch-1" || store.createCalls != 1 {
		t.Fatalf("valid settlement draft rejected: %+v calls=%d err=%v", got, store.createCalls, err)
	}
	request.CutoffAt = now.Add(time.Minute)
	if _, err := service.CreateBatch(context.Background(), request); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("future cutoff must fail: %v", err)
	}
	request.CutoffAt = now
	request.IdempotencyKey = " "
	if _, err := service.CreateBatch(context.Background(), request); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("blank idempotency key must fail: %v", err)
	}
}

func TestSettlementServiceValidatesListBoundsAndChecker(t *testing.T) {
	store := &fakeStore{batch: Batch{ID: "batch-1", CreatedBy: "admin-1", Status: "draft"}}
	service := NewService(store, fixedClock{now: time.Now().UTC()})
	if _, err := service.List(context.Background(), ListFilter{MerchantUserID: strings.Repeat("x", 257), Limit: 10}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("oversized merchant filter must fail: %v", err)
	}
	if _, err := service.List(context.Background(), ListFilter{Limit: 101}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("oversized list must fail: %v", err)
	}
	if _, err := service.Approve(context.Background(), "batch-1", "admin-1"); !errors.Is(err, ErrSelfApproval) {
		t.Fatalf("maker must not approve settlement: %v", err)
	}
	got, err := service.Approve(context.Background(), "batch-1", "admin-2")
	if err != nil || got.Status != "approved" || got.ApprovedBy != "admin-2" {
		t.Fatalf("independent checker approval failed: %+v err=%v", got, err)
	}
}
