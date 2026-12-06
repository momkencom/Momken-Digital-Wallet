package reconciliation

import (
	"context"
	"errors"
	"testing"
	"time"
)

type schedulerStoreFake struct {
	claimed   bool
	completed bool
	failed    string
	claimErr  error
}

func (s *schedulerStoreFake) Claim(_ context.Context, _ string, _ time.Time, _ time.Duration) (bool, error) {
	if s.claimErr != nil {
		return false, s.claimErr
	}
	if s.claimed {
		return false, nil
	}
	s.claimed = true
	return true, nil
}
func (s *schedulerStoreFake) Complete(_ context.Context, _ string, runID string) error {
	if runID == "" {
		return errors.New("missing run id")
	}
	s.completed = true
	return nil
}
func (s *schedulerStoreFake) Fail(_ context.Context, _ string, message string) error {
	s.failed = message
	s.claimed = false
	return nil
}

type runServiceFake struct {
	calls int
	err   error
}

func (s *runServiceFake) Create(context.Context, string) (SavedRun, error) {
	s.calls++
	if s.err != nil {
		return SavedRun{}, s.err
	}
	return SavedRun{ID: "run-1"}, nil
}

type runCreator interface {
	Create(context.Context, string) (SavedRun, error)
}

func TestDailySchedulerClaimsAndCompletesOneRunPerDate(t *testing.T) {
	store := &schedulerStoreFake{}
	runner := &runServiceFake{}
	s := NewDailyScheduler(store, runner, "admin-system", 2*time.Hour)
	date := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	if err := s.RunDate(context.Background(), date); err != nil {
		t.Fatal(err)
	}
	if !store.completed || runner.calls != 1 {
		t.Fatalf("scheduler did not complete: store=%#v calls=%d", store, runner.calls)
	}
	if err := s.RunDate(context.Background(), date); err != nil {
		t.Fatal(err)
	}
	if runner.calls != 1 {
		t.Fatalf("same date executed twice: %d", runner.calls)
	}
}
func TestDailySchedulerPersistsFailureForRetry(t *testing.T) {
	store := &schedulerStoreFake{}
	runner := &runServiceFake{err: errors.New("preview unavailable")}
	s := NewDailyScheduler(store, runner, "admin-system", time.Minute)
	if err := s.RunDate(context.Background(), time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)); err == nil {
		t.Fatal("expected run failure")
	}
	if store.failed == "" || store.completed {
		t.Fatalf("failure was not recorded: %#v", store)
	}
}
func TestDailySchedulerRejectsMissingSystemActor(t *testing.T) {
	s := NewDailyScheduler(&schedulerStoreFake{}, &runServiceFake{}, "", time.Minute)
	if err := s.RunDate(context.Background(), time.Now()); err == nil {
		t.Fatal("expected missing actor error")
	}
}

func TestDailySchedulerCanRetryAfterRecordedFailure(t *testing.T) {
	store := &schedulerStoreFake{}
	runner := &runServiceFake{err: errors.New("temporary failure")}
	s := NewDailyScheduler(store, runner, "admin-system", time.Minute)
	day := time.Date(2026, 12, 6, 0, 0, 0, 0, time.UTC)
	if err := s.RunDate(context.Background(), day); err == nil {
		t.Fatal("expected first attempt to fail")
	}
	runner.err = nil
	if err := s.RunDate(context.Background(), day); err != nil {
		t.Fatal(err)
	}
	if runner.calls != 2 || !store.completed {
		t.Fatalf("retry did not complete: calls=%d store=%#v", runner.calls, store)
	}
}
