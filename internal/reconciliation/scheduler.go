package reconciliation

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"
)

var ErrSchedulerUnavailable = errors.New("reconciliation scheduler unavailable")

type ScheduleStore interface {
	Claim(context.Context, string, time.Time, time.Duration) (bool, error)
	Complete(context.Context, string, string) error
	Fail(context.Context, string, string) error
}
type RunCreator interface {
	Create(context.Context, string) (SavedRun, error)
}
type DailyScheduler struct {
	store ScheduleStore
	runs  RunCreator
	actor string
	lease time.Duration
}

func NewDailyScheduler(store ScheduleStore, runs RunCreator, actor string, lease time.Duration) *DailyScheduler {
	return &DailyScheduler{store: store, runs: runs, actor: strings.TrimSpace(actor), lease: lease}
}
func (s *DailyScheduler) RunDate(ctx context.Context, day time.Time) error {
	if s == nil || s.store == nil || s.runs == nil || s.actor == "" || s.lease < time.Minute {
		return ErrSchedulerUnavailable
	}
	date := day.UTC().Format("2006-01-02")
	claimed, err := s.store.Claim(ctx, date, time.Now().UTC(), s.lease)
	if err != nil {
		return err
	}
	if !claimed {
		return nil
	}
	run, err := s.runs.Create(ctx, s.actor)
	if err != nil {
		if failErr := s.store.Fail(ctx, date, truncateError(err)); failErr != nil {
			return errors.Join(err, failErr)
		}
		return err
	}
	if run.ID == "" {
		err = errors.New("reconciliation run returned empty ID")
		if failErr := s.store.Fail(ctx, date, truncateError(err)); failErr != nil {
			return errors.Join(err, failErr)
		}
		return err
	}
	if err = s.store.Complete(ctx, date, run.ID); err != nil {
		return err
	}
	return nil
}
func (s *DailyScheduler) Start(ctx context.Context, utcTime string) error {
	parsed, err := time.Parse("15:04", utcTime)
	if err != nil {
		return fmt.Errorf("invalid reconciliation schedule time: %w", err)
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case now := <-ticker.C:
			utc := now.UTC()
			if utc.Hour() < parsed.Hour() || (utc.Hour() == parsed.Hour() && utc.Minute() < parsed.Minute()) {
				continue
			}
			if err := s.RunDate(ctx, utc); err != nil {
				log.Printf("daily reconciliation report failed for %s: %v", utc.Format("2006-01-02"), err)
			}
		}
	}
}
func truncateError(err error) string {
	msg := strings.TrimSpace(err.Error())
	if len(msg) > 500 {
		return msg[:500]
	}
	return msg
}
