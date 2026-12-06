package reconciliation

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrDeliveryTemporary = errors.New("temporary notification delivery failure")

type DeliveryJob struct {
	ID                string
	AlertID           string
	RecipientID       string
	Channel           DeliveryChannel
	Address           string
	Attempts          int
	LeaseUntil        time.Time
	Reference         string
	Finding           Finding
	Severity          AlertSeverity
	Currency          string
	ApplicationStatus string
}
type DeliveryQueue interface {
	Claim(context.Context, time.Duration) (*DeliveryJob, error)
	Complete(context.Context, DeliveryJob, string) error
	Fail(context.Context, DeliveryJob, error, bool) error
}
type NotificationSender interface {
	Send(context.Context, DeliveryJob) (string, error)
}
type DeliveryWorker struct {
	Queue       DeliveryQueue
	Sender      NotificationSender
	Lease       time.Duration
	MaxAttempts int
}

func (w DeliveryWorker) RunOne(ctx context.Context) (bool, error) {
	if w.Queue == nil || w.Sender == nil {
		return false, errors.New("notification delivery worker is not configured")
	}
	lease := w.Lease
	if lease < time.Minute || lease > 15*time.Minute {
		lease = 2 * time.Minute
	}
	max := w.MaxAttempts
	if max < 1 || max > 20 {
		max = 5
	}
	job, err := w.Queue.Claim(ctx, lease)
	if err != nil {
		return false, err
	}
	if job == nil {
		return false, nil
	}
	providerID, sendErr := w.Sender.Send(ctx, *job)
	if sendErr == nil {
		if strings.TrimSpace(providerID) == "" {
			sendErr = errors.New("provider returned empty acceptance id")
		} else if err = w.Queue.Complete(ctx, *job, providerID); err != nil {
			return true, err
		} else {
			return true, nil
		}
	}
	retry := errors.Is(sendErr, ErrDeliveryTemporary) && job.Attempts < max
	if err = w.Queue.Fail(ctx, *job, sendErr, retry); err != nil {
		return true, err
	}
	return true, nil
}

type PostgresDeliveryQueue struct{ pool *pgxpool.Pool }

func NewPostgresDeliveryQueue(pool *pgxpool.Pool) *PostgresDeliveryQueue {
	return &PostgresDeliveryQueue{pool: pool}
}
func (q *PostgresDeliveryQueue) Claim(ctx context.Context, lease time.Duration) (*DeliveryJob, error) {
	if q == nil || q.pool == nil {
		return nil, errors.New("notification queue unavailable")
	}
	if lease < time.Minute || lease > 15*time.Minute {
		return nil, errors.New("invalid delivery lease")
	}
	var j DeliveryJob
	err := q.pool.QueryRow(ctx, `WITH candidate AS (
  SELECT o.id FROM wallet_reconciliation_notification_outbox o
  JOIN wallet_reconciliation_notification_recipients r ON r.id=o.recipient_id AND r.enabled
  WHERE ((o.status IN ('pending','failed') AND o.next_attempt_at<=now()) OR (o.status='processing' AND o.lease_until<now()))
  ORDER BY o.next_attempt_at,o.created_at,o.id LIMIT 1 FOR UPDATE OF o SKIP LOCKED
 ), claimed AS (
  UPDATE wallet_reconciliation_notification_outbox o SET status='processing',attempts=o.attempts+1,lease_until=now()+($1::bigint*interval '1 millisecond'),updated_at=now()
  FROM candidate c WHERE o.id=c.id RETURNING o.id,o.alert_id,o.recipient_id,o.channel,o.attempts,o.lease_until
 )
 SELECT c.id,c.alert_id,c.recipient_id,c.channel,c.attempts,c.lease_until,r.address,a.reference,a.finding,a.severity,a.currency,a.application_status
 FROM claimed c JOIN wallet_reconciliation_notification_recipients r ON r.id=c.recipient_id
 JOIN wallet_reconciliation_alerts a ON a.id=c.alert_id`, lease.Milliseconds()).Scan(&j.ID, &j.AlertID, &j.RecipientID, &j.Channel, &j.Attempts, &j.LeaseUntil, &j.Address, &j.Reference, &j.Finding, &j.Severity, &j.Currency, &j.ApplicationStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &j, nil
}
func (q *PostgresDeliveryQueue) Complete(ctx context.Context, j DeliveryJob, providerID string) error {
	if q == nil || q.pool == nil || j.ID == "" || providerID == "" {
		return errors.New("invalid delivery completion")
	}
	tx, err := q.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE wallet_reconciliation_notification_outbox SET status='sent',provider_message_id=$2,last_error='',lease_until=NULL,updated_at=now() WHERE id=$1 AND status='processing' AND lease_until=$3`, j.ID, providerID, j.LeaseUntil)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("delivery lease lost")
	}
	_, err = tx.Exec(ctx, `INSERT INTO wallet_reconciliation_notification_attempts(delivery_id,attempt_number,outcome,provider_message_id) VALUES($1,$2,'accepted',$3)`, j.ID, j.Attempts, providerID)
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}
func (q *PostgresDeliveryQueue) Fail(ctx context.Context, j DeliveryJob, cause error, retry bool) error {
	if q == nil || q.pool == nil || j.ID == "" || j.Attempts < 1 {
		return errors.New("invalid delivery failure")
	}
	status := "dead_letter"
	outcome := "permanent_failure"
	next := time.Time{}
	if retry {
		status = "failed"
		outcome = "retryable_failure"
		next = DeliveryRetryAt(time.Now(), j.Attempts)
	}
	message := "delivery failed"
	if cause != nil {
		message = cause.Error()
	}
	if len(message) > 240 {
		message = message[:240]
	}
	tx, err := q.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `UPDATE wallet_reconciliation_notification_outbox SET status=$2,next_attempt_at=CASE WHEN $2='failed' THEN $3 ELSE next_attempt_at END,lease_until=NULL,last_error=$4,updated_at=now() WHERE id=$1 AND status='processing' AND lease_until=$5`, j.ID, status, next, message, j.LeaseUntil)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("delivery lease lost")
	}
	_, err = tx.Exec(ctx, `INSERT INTO wallet_reconciliation_notification_attempts(delivery_id,attempt_number,outcome,error_code) VALUES($1,$2,$3,$4)`, j.ID, j.Attempts, outcome, fmt.Sprintf("attempt_%d", j.Attempts))
	if err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// Run starts a bounded pool of delivery workers. It exits after ctx is cancelled.
func (w DeliveryWorker) Run(ctx context.Context, concurrency int, pollInterval time.Duration, onError func(error)) error {
	if w.Queue == nil || w.Sender == nil {
		return errors.New("notification delivery worker is not configured")
	}
	if concurrency < 1 || concurrency > 16 {
		return errors.New("delivery concurrency must be between 1 and 16")
	}
	if pollInterval < 100*time.Millisecond || pollInterval > time.Minute {
		return errors.New("delivery poll interval must be between 100ms and 1m")
	}
	var workers sync.WaitGroup
	for i := 0; i < concurrency; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			timer := time.NewTimer(0)
			defer timer.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-timer.C:
				}
				worked, err := w.RunOne(ctx)
				if err != nil && onError != nil && !errors.Is(err, context.Canceled) {
					onError(err)
				}
				wait := pollInterval
				if worked && err == nil {
					wait = 10 * time.Millisecond
				}
				timer.Reset(wait)
			}
		}()
	}
	<-ctx.Done()
	workers.Wait()
	return nil
}
