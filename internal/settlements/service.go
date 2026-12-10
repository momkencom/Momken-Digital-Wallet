package settlements

import (
	"context"
	"strings"
	"time"
)

type Clock interface{ Now() time.Time }
type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now().UTC() }

type Service struct {
	store  Store
	clock  Clock
	ledger ReconciliationLedger
}

func NewService(store Store, clock Clock) *Service {
	return NewServiceWithLedger(store, nil, clock)
}

func NewServiceWithLedger(store Store, ledger ReconciliationLedger, clock Clock) *Service {
	if clock == nil {
		clock = systemClock{}
	}
	return &Service{store: store, clock: clock, ledger: ledger}
}

func (s *Service) CreateBatch(ctx context.Context, in CreateRequest) (Batch, error) {
	if s == nil || s.store == nil || validateCreateRequest(in, s.clock.Now().UTC()) != nil {
		return Batch{}, ErrInvalidRequest
	}
	batch, _, err := s.store.CreateBatch(ctx, in)
	return batch, err
}

func (s *Service) GetBatch(ctx context.Context, id string) (Batch, []Item, error) {
	if s == nil || s.store == nil || strings.TrimSpace(id) == "" || id != strings.TrimSpace(id) {
		return Batch{}, nil, ErrInvalidRequest
	}
	return s.store.GetBatch(ctx, id)
}

func (s *Service) List(ctx context.Context, filter ListFilter) ([]Batch, error) {
	if s == nil || s.store == nil || validateListFilter(filter) != nil {
		return nil, ErrInvalidRequest
	}
	return s.store.ListBatches(ctx, filter)
}

func (s *Service) Approve(ctx context.Context, id, checkerID string) (Batch, error) {
	if s == nil || s.store == nil || strings.TrimSpace(id) == "" || id != strings.TrimSpace(id) ||
		strings.TrimSpace(checkerID) == "" || checkerID != strings.TrimSpace(checkerID) {
		return Batch{}, ErrInvalidRequest
	}
	batch, _, err := s.store.GetBatch(ctx, id)
	if err != nil {
		return Batch{}, err
	}
	if batch.Status != "draft" {
		return Batch{}, ErrInvalidState
	}
	if batch.CreatedBy == checkerID {
		return Batch{}, ErrSelfApproval
	}
	return s.store.ApproveBatch(ctx, id, checkerID)
}

func (s *Service) Cancel(ctx context.Context, id, actorID string) (Batch, error) {
	if s == nil || s.store == nil || strings.TrimSpace(id) == "" || id != strings.TrimSpace(id) ||
		strings.TrimSpace(actorID) == "" || actorID != strings.TrimSpace(actorID) {
		return Batch{}, ErrInvalidRequest
	}
	batch, _, err := s.store.GetBatch(ctx, id)
	if err != nil {
		return Batch{}, err
	}
	if batch.Status == "cancelled" {
		return batch, nil
	}
	if batch.Status != "draft" {
		return Batch{}, ErrInvalidState
	}
	return s.store.CancelBatch(ctx, id, actorID)
}
